#!/usr/bin/env python3
"""Plan the `go test` invocations for one CI test shard.

Usage: shard_plan.py INDEX COUNT LISTING
       shard_plan.py --check COUNT LISTING

LISTING is the output of `go test -list '.*' ./...`. Every top-level test is
assigned to a shard by the POSIX cksum of "package.Name" modulo COUNT, the same
stable split the shell script used before, so it needs no timing data.

For INDEX the plan is printed on stdout, one invocation per line:
    <-run pattern> TAB <package> [<package> ...]
and a one-line summary goes to stderr.

Packages are packed into as few invocations as the argument length allows,
because each `go test` invocation runs to completion before the next starts:
a shard split into several invocations waits for the slowest package of each
in turn instead of running them side by side. One `-run` pattern covers every
package of an invocation, so a test name selected in one package also runs in
another package of the same invocation that has a test with that name; this
costs time but never skips a test.

--check verifies that the shards together select every listed test exactly
once and that every listed test runs in at least one invocation.
"""

import sys

# Linux limits one argument to 128 KiB (MAX_ARG_STRLEN); stay well below it.
MAX_PATTERN_BYTES = 96 * 1024

# The packages that take longest in every shard. They are passed to `go test`
# first so they start first and the small packages fill in beside them,
# instead of a slow package starting last and running on alone.
HEAVY_PACKAGES = ("internal/app", "internal/tui")


def run_order(pkg):
    """Sort key: heavy packages first, in HEAVY_PACKAGES order, then by name."""
    for rank, suffix in enumerate(HEAVY_PACKAGES):
        if pkg == suffix or pkg.endswith("/" + suffix):
            return (rank, pkg)
    return (len(HEAVY_PACKAGES), pkg)

_CRC_TABLE = []
for _i in range(256):
    _c = _i << 24
    for _ in range(8):
        _c = ((_c << 1) ^ 0x04C11DB7) if _c & 0x80000000 else (_c << 1)
    _CRC_TABLE.append(_c & 0xFFFFFFFF)


def cksum(data: bytes) -> int:
    """POSIX cksum(1) CRC, so the split matches `cksum | cut -d' ' -f1`."""
    crc = 0
    for b in data:
        crc = ((crc << 8) & 0xFFFFFFFF) ^ _CRC_TABLE[(crc >> 24) ^ b]
    n = len(data)
    while n:
        crc = ((crc << 8) & 0xFFFFFFFF) ^ _CRC_TABLE[(crc >> 24) ^ (n & 0xFF)]
        n >>= 8
    return (~crc) & 0xFFFFFFFF


def parse_listing(text):
    """Return {package: [test names]} from `go test -list` output."""
    packages = {}
    pending = []
    for line in text.splitlines():
        if line.startswith("ok") and "\t" in line:
            fields = line.split("\t")
            if len(fields) > 1 and pending:
                packages.setdefault(fields[1].strip(), []).extend(pending)
            pending = []
        elif line.startswith(("Test", "Example", "Fuzz")):
            pending.append(line.strip())
    return packages


def select(packages, index, count):
    """Return {package: [names]} of the tests that belong to shard index."""
    chosen = {}
    for pkg, names in packages.items():
        mine = [n for n in names if cksum(f"{pkg}.{n}".encode()) % count == index]
        if mine:
            chosen[pkg] = mine
    return chosen


def pattern(names):
    return "^(" + "|".join(sorted(set(names))) + ")$"


def plan(chosen):
    """Pack packages into invocations; return [(pattern, [packages])]."""
    invocations = []
    batch_pkgs, batch_names, batch_len = [], set(), 0

    def flush():
        nonlocal batch_pkgs, batch_names, batch_len
        if batch_pkgs:
            invocations.append((pattern(batch_names), batch_pkgs))
        batch_pkgs, batch_names, batch_len = [], set(), 0

    for pkg in sorted(chosen, key=run_order):
        names = sorted(set(chosen[pkg]))
        size = sum(len(n) + 1 for n in names)
        if size > MAX_PATTERN_BYTES:
            # One package alone exceeds the limit: give it its own chunks.
            flush()
            chunk, chunk_len = [], 0
            for n in names:
                if chunk and chunk_len + len(n) + 1 > MAX_PATTERN_BYTES:
                    invocations.append((pattern(chunk), [pkg]))
                    chunk, chunk_len = [], 0
                chunk.append(n)
                chunk_len += len(n) + 1
            if chunk:
                invocations.append((pattern(chunk), [pkg]))
            continue
        new = [n for n in names if n not in batch_names]
        added = sum(len(n) + 1 for n in new)
        if batch_pkgs and batch_len + added > MAX_PATTERN_BYTES:
            flush()
            new, added = names, size
        batch_pkgs.append(pkg)
        batch_names.update(new)
        batch_len += added
    flush()
    return invocations


def check(packages, count):
    total = sum(len(set(v)) for v in packages.values())
    seen = {}
    runs = {}
    for index in range(count):
        chosen = select(packages, index, count)
        for pkg, names in chosen.items():
            for n in names:
                seen[(pkg, n)] = seen.get((pkg, n), 0) + 1
        for pat, pkgs in plan(chosen):
            wanted = set(pat[2:-2].split("|"))
            for pkg in pkgs:
                for n in packages[pkg]:
                    if n in wanted:
                        runs[(pkg, n)] = runs.get((pkg, n), 0) + 1
    missing = [k for k in ((p, n) for p, v in packages.items() for n in v) if k not in runs]
    doubled = [k for k, v in seen.items() if v != 1]
    extra = sum(v - 1 for v in runs.values())
    print(f"{count} shards: {total} tests, {len(seen)} selected, "
          f"{len(missing)} never run, {len(doubled)} selected twice, "
          f"{extra} extra runs from shared patterns")
    return 0 if not missing and not doubled and len(seen) == total else 1


def main(argv):
    if len(argv) == 4 and argv[1] == "--check":
        count = int(argv[2])
        with open(argv[3], encoding="utf-8") as f:
            return check(parse_listing(f.read()), count)
    if len(argv) != 4:
        print("\n".join(__doc__.strip().splitlines()[2:4]), file=sys.stderr)
        return 2
    index, count = int(argv[1]), int(argv[2])
    if count < 1 or not 0 <= index < count:
        print(f"invalid shard {index}/{count}", file=sys.stderr)
        return 2
    with open(argv[3], encoding="utf-8") as f:
        chosen = select(parse_listing(f.read()), index, count)
    invocations = plan(chosen)
    tests = sum(len(v) for v in chosen.values())
    print(f"shard {index}/{count}: {tests} tests in {len(chosen)} packages, "
          f"{len(invocations)} go test invocation(s)", file=sys.stderr)
    for pat, pkgs in invocations:
        print(pat + "\t" + " ".join(pkgs))
    return 0


if __name__ == "__main__":
    sys.exit(main(sys.argv))

#!/usr/bin/env python3
"""Run one group of the tools/tests suite, so CI can run the groups side by side.

Usage: tool_tests.py GROUP
       tool_tests.py --check

The release-build and board-walk tests take most of the suite's time, so each
is a group of its own; every other test_*.py file belongs to the group "rest",
so a new test file is never left out. Each file is loaded the way
`python3 -m unittest discover -s tools/tests` loads it.

--check verifies that the groups together hold exactly the tests a plain
discover of tools/tests finds, each in one group.
"""

import pathlib
import sys
import unittest

TESTS = pathlib.Path(__file__).resolve().parents[1] / "tests"

# Slow files that get a CI job of their own. Everything else is "rest".
GROUPS = {
    "release-build": ["test_build_release.py"],
    "board-walk": ["test_board_walk.py"],
}
REST = "rest"


def files_of(group):
    if group in GROUPS:
        return GROUPS[group]
    named = {f for files in GROUPS.values() for f in files}
    return sorted(p.name for p in TESTS.glob("test_*.py") if p.name not in named)


def load(files):
    loader = unittest.TestLoader()
    suite = unittest.TestSuite()
    for name in files:
        if not (TESTS / name).is_file():
            raise SystemExit(f"tools/tests/{name} is missing; update tools/ci/tool_tests.py")
        suite.addTests(loader.discover(str(TESTS), pattern=name))
    return suite


def ids(suite):
    out = []
    for test in suite:
        if isinstance(test, unittest.TestSuite):
            out.extend(ids(test))
        else:
            out.append(test.id())
    return out


def check():
    whole = ids(unittest.TestLoader().discover(str(TESTS)))
    seen = []
    for group in [*GROUPS, REST]:
        seen.extend(ids(load(files_of(group))))
    missing = sorted(set(whole) - set(seen))
    doubled = sorted({t for t in seen if seen.count(t) > 1})
    print(f"tools/tests: {len(whole)} tests, {len(seen)} in groups, "
          f"{len(missing)} missing, {len(doubled)} in two groups")
    for t in missing:
        print(f"  missing: {t}")
    for t in doubled:
        print(f"  doubled: {t}")
    return 0 if not missing and not doubled and len(seen) == len(whole) else 1


def main(argv):
    if len(argv) == 2 and argv[1] == "--check":
        return check()
    if len(argv) != 2 or argv[1] not in [*GROUPS, REST]:
        print(f"usage: {argv[0]} {{{'|'.join([*GROUPS, REST])}}} | --check", file=sys.stderr)
        return 2
    suite = load(files_of(argv[1]))
    if suite.countTestCases() == 0:
        print(f"group {argv[1]} holds no tests", file=sys.stderr)
        return 1
    result = unittest.TextTestRunner(verbosity=2).run(suite)
    return 0 if result.wasSuccessful() else 1


if __name__ == "__main__":
    sys.exit(main(sys.argv))

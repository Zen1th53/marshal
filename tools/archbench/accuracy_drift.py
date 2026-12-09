"""Exercise the CLI check with isolated commits based on one accepted draft."""
import ast
import json
from pathlib import Path, PurePosixPath
import posixpath
import random
import re
import subprocess
import tempfile

from accuracy import ENV, GIT, command, failure, git, initialize
from accuracy_metrics import fraction, lift, ownership

TRIALS = 5
MAX_FILES = 3500


def candidates(repo, reference, draft):
    components = draft["contract"]["components"]
    owners = ownership(components, reference["files"])
    existing = set(lift(reference, owners))
    existing.update((p["id"], dep) for p in components for dep in p.get("dependencies", []))
    groups = {}
    for file, matching in owners.items():
        if len(matching) == 1:
            part = next(iter(matching))
            groups.setdefault(part, []).append(file)
    pkg_paths = {target: pkg for pkg, target in reference.get("package_paths", {}).items()}
    packages = reference.get("file_packages", {})
    adjacency = {}
    for site in reference["sites"]:
        if site["file"].endswith(".go"):
            adjacency.setdefault(packages[site["file"]], set()).add(site["spec"])

    def reachable(pkg):
        visited, queue = set(), [pkg]
        while queue:
            item = queue.pop()
            if item not in visited:
                visited.add(item)
                queue.extend(adjacency.get(item, ()))
        return visited

    module_index = reference.get("module_index", {})
    python_roots = reference.get("python_roots", {})
    names_by_root = {root: {file: name for name, file in modules.items()}
                     for root, modules in module_index.items()}

    def python_name(source, target):
        roots = python_roots.get(source, ())
        names = [names_by_root[root][target] for root in roots if target in names_by_root[root]]
        for name in names:
            found = next((module_index[root][name] for root in roots if name in module_index[root]), None)
            if found == target:
                return name
        return None

    rng = random.Random(713)
    pairs = [(a, b) for a in sorted(groups) for b in sorted(groups) if a != b and (a, b) not in existing]
    rng.shuffle(pairs)
    for a, b in pairs:
        sources, targets = groups[a][:], groups[b][:]
        rng.shuffle(sources)
        rng.shuffle(targets)
        for source in sources:
            raw = (repo / source).read_bytes()
            for target in targets:
                suffix = PurePosixPath(source).suffix
                if suffix == ".go":
                    pkg = pkg_paths.get(str(PurePosixPath(target).parent))
                    source_pkg = packages.get(source)
                    if not pkg or not source_pkg or target.endswith("_test.go") or source.endswith("_test.go"):
                        continue
                    if not target.endswith(".go") or source_pkg in reachable(pkg) or "/internal/" in pkg and not (
                        source_pkg == pkg.split("/internal/")[0] or source_pkg.startswith(pkg.split("/internal/")[0] + "/")
                    ):
                        continue
                    declaration = re.search(rb"(?m)^package\s+(\w+)[^\n]*\n", raw)
                    target_decl = re.search(rb"(?m)^package\s+(\w+)", (repo / target).read_bytes())
                    if not declaration or not target_decl or target_decl[1] == b"main":
                        continue
                    insertion = declaration.end()
                    spec = pkg
                    changed = raw[:insertion] + f'\nimport _ "{spec}"\n'.encode() + raw[insertion:]
                    line = raw[:insertion].count(b"\n") + 2
                elif suffix == ".py":
                    spec = python_name(source, target)
                    if not spec or not raw.isascii():
                        continue
                    changed = raw + f"\nimport {spec}\n".encode()
                    try:
                        ast.parse(changed)
                    except SyntaxError:
                        continue
                    line = raw.count(b"\n") + 2
                else:
                    spec = posixpath.relpath(target, str(PurePosixPath(source).parent))
                    if not spec.startswith("."):
                        spec = "./" + spec
                    changed = raw + f"\n;void import({json.dumps(spec)});\n".encode()
                    line = raw.count(b"\n") + 2
                yield source, target, spec, line, a, b, changed, raw
                break
            else:
                continue
            break


def check(binary, repo, rev, output):
    args = (binary, "--json", "architecture", "check", "--commit", rev)
    result = subprocess.run(args, cwd=repo, env=ENV, capture_output=True, timeout=120)
    output.write_bytes(result.stdout)
    if result.returncode not in {0, 10, 11}:
        raise ValueError(f"architecture check exited {result.returncode}")
    return json.loads(result.stdout)


def mutate(repo, binary, helper, sha, reference, draft, folder):
    if reference.get("sites") is None or len(reference["files"]) > MAX_FILES:
        return dict(status="not selected", reason=f"requires a reference graph and at most {MAX_FILES:,} source files")
    trials = []
    for candidate in candidates(repo, reference, draft):
        trials.append(candidate)
        if len(trials) == TRIALS:
            break
    out = dict(status="ok", requested_each=TRIALS, candidate_pairs=len(trials), cases=[])
    neutral = list(dict.fromkeys(trial[0] for trial in trials))
    remaining = sorted(set(reference["files"]) - set(neutral))
    random.Random(713).shuffle(remaining)
    neutral.extend(remaining[:TRIALS - len(neutral)])
    if len(trials) < TRIALS:
        out["status"] = "fewer eligible import pairs"
    if not neutral:
        return dict(out, status="not run", reason="no eligible source files")
    try:
        with tempfile.TemporaryDirectory(dir=folder, prefix="mutations-") as work:
            root = Path(work) / "repo"
            command((*GIT, "clone", "--quiet", "--no-hardlinks", "--branch", "archbench", repo, root))
            git(root, "switch", "-c", "mutations", sha)
            initialize(helper, root)
            baseline_commit = git(root, "rev-parse", "HEAD").decode().strip()
            registered = json.loads(command((binary, "--json", "architecture", "create", "--register"), root))
            if not registered.get("registered") or registered["contract"]["components"] != draft["contract"]["components"]:
                raise ValueError("registration did not preserve measured parts")
            command((helper, "accuracy-accept", root), root)
            baseline = check(binary, root, baseline_commit, folder / "check-baseline.json")
            out["baseline_status"] = baseline["status"]
            original = {json.dumps(f, sort_keys=True) for f in baseline["findings"]}
            cases = [("import", *trial) for trial in trials]
            for source in neutral:
                raw = (root / source).read_bytes()
                prefix = "#" if source.endswith(".py") else "//"
                edited = raw + f"\n{prefix} Architecture benchmark edit\n".encode()
                cases.append(("neutral", source, None, None, None, None, None, edited, raw))
            for i, (kind, source, target, spec, line, a, b, changed, raw) in enumerate(cases, 1):
                (root / source).write_bytes(changed)
                try:
                    git(root, "add", "--", source)
                    tree = git(root, "write-tree").decode().strip()
                    rev = git(root, "commit-tree", tree, "-p", baseline_commit, "-m", "Benchmark mutation").decode().strip()
                    report = check(binary, root, rev, folder / f"check-{kind}-{i}.json")
                finally:
                    (root / source).write_bytes(raw)
                    git(root, "reset", "-q", baseline_commit, "--", source)
                added = [f for f in report["findings"] if json.dumps(f, sort_keys=True) not in original]
                flagged = (any(f.get("part") == a and f.get("uses") == b and
                               f.get("file") == source and f.get("kind") == "undeclared_dependency"
                               for f in added) if kind == "import" else bool(added))
                out["cases"].append(dict(kind=kind, file=source, target=target, spec=spec,
                                         line=line, source_part=a, target_part=b, flagged=flagged,
                                         new_findings=len(added), status=report["status"]))
    except (ValueError, OSError, subprocess.SubprocessError) as exc:
        out.update(status="incomplete", reason=failure(exc))
        if isinstance(exc, subprocess.CalledProcessError):
            (folder / "mutation.stderr").write_bytes(exc.stderr or exc.stdout or b"")
    for kind, metric in (("import", "detection"), ("neutral", "false_alarm")):
        outcomes = [case["flagged"] for case in out["cases"] if case["kind"] == kind]
        out[metric] = fraction(sum(outcomes), len(outcomes))
    return out

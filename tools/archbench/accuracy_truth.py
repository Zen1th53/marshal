"""Independent reference graphs for the pinned, tracked source trees."""
import ast
import importlib.util
import json
import os
import posixpath
import tomllib
from pathlib import Path, PurePosixPath
import subprocess
import tokenize

from accuracy import HERE, ENV, command, git, write_json

EXTENSIONS = {"Go": {".go"}, "Python": {".py"}, "JS/TS": {".js", ".jsx", ".mjs", ".cjs",
              ".ts", ".tsx", ".mts", ".cts"}, "Rust": {".rs"}}


def python_roots(repo, tracked):
    projects = {PurePosixPath("."): ("src", ".", "tests")}
    if tracked is None:
        return projects
    for file in tracked:
        if PurePosixPath(file).name != "pyproject.toml":
            continue
        directory = PurePosixPath(file).parent
        try:
            with (repo / file).open("rb") as stream:
                data = tomllib.load(stream)
        except (OSError, ValueError):
            continue
        tool = data.get("tool", {})
        setuptools = tool.get("setuptools", {})
        declared = setuptools.get("package-dir", {}).get("", "")
        find = setuptools.get("packages", {})
        nested = find.get("find", {}).get("where", []) if isinstance(find, dict) else []
        pytest = tool.get("pytest", {}).get("ini_options", {}).get("pythonpath", [])
        if isinstance(pytest, str):
            pytest = pytest.split()
        projects[directory] = tuple(dict.fromkeys(
            value for value in [declared, *nested, *pytest, "src", ".", "tests"] if value
        ))
    return projects


def file_relative_path(node, filename):
    """Evaluate common literal path operations rooted at the current file."""
    if isinstance(node, ast.Name) and node.id == "__file__":
        return str(filename)
    if isinstance(node, ast.Constant) and isinstance(node.value, str):
        return node.value
    if not isinstance(node, ast.Call):
        return None
    func = ast.unparse(node.func)
    parts = [file_relative_path(arg, filename) for arg in node.args]
    if not parts or any(part is None for part in parts):
        return None
    if func in {"os.path.join", "join"}:
        return posixpath.join(*parts)
    if len(parts) == 1:
        if func in {"os.path.dirname", "dirname"}:
            return posixpath.dirname(parts[0])
        if func in {"os.path.abspath", "abspath", "str"}:
            return posixpath.normpath(parts[0])
    return None


def python_graph(repo, sources, tracked=None):
    projects = python_roots(repo, tracked)
    known = [PurePosixPath(file) for file in sources]
    lookup = {}
    # Every module can be addressed by a literal repository-backed search root.
    for path in known:
        for root in path.parents:
            parts = list(path.relative_to(root).with_suffix("").parts)
            if parts[-1] == "__init__":
                parts.pop()
            if parts and all(part.isidentifier() for part in parts):
                key = root, ".".join(parts)
                if key not in lookup or path.stem == "__init__":
                    lookup[key] = str(path)

    sites, initializers, notes, packages, roots_by_file = [], [], [], {}, {}
    source_paths = set(known)
    for file in sources:
        path = PurePosixPath(file)
        project = next(root for root in path.parents if root in projects)
        specific = [project / entry for entry in projects[project]]
        roots = tuple(dict.fromkeys(specific + [PurePosixPath(entry) for entry in projects[PurePosixPath(".")]]))
        root = next(root for root in roots if path.is_relative_to(root))
        package = ".".join(path.relative_to(root).parent.parts)
        packages[file] = package

        try:
            with tokenize.open(repo / file) as stream:
                tree = ast.parse(stream.read(), filename=file)
        except (SyntaxError, UnicodeError, LookupError, ValueError):
            notes.append(file + ": Python AST parse failed")
            continue

        nodes = sorted((n for n in ast.walk(tree) if hasattr(n, "lineno")),
                       key=lambda n: (n.lineno, n.col_offset))
        dynamic = set()
        added_roots = []
        for node in nodes:
            if isinstance(node, ast.Call):
                func = ast.unparse(node.func)
                if func in {"sys.path.insert", "sys.path.append"} and node.args:
                    resolved = file_relative_path(node.args[-1], path)
                    if resolved is not None and not resolved.startswith(("/", "../")):
                        added_roots.insert(0, PurePosixPath(resolved))
            with_paths = tuple(added_roots) + roots

            def find(name, relative=False):
                search = (root,) if relative else with_paths
                return next((lookup[r, name] for r in search if (r, name) in lookup), None)

            def add(spec, target):
                if target and target != file:
                    sites.append(dict(file=file, line=node.lineno, spec=spec, target=target))
                if not target or spec.startswith("."):
                    return
                # Absolute dotted imports can also load the parent packages.
                # Record them separately from the explicitly named targets.
                path = PurePosixPath(target)
                directory = path.parent.parent if path.name == "__init__.py" else path.parent
                name = spec.split(".")
                for length in range(len(name) - 1, 0, -1):
                    initializer = directory / "__init__.py"
                    if initializer in source_paths and initializer.as_posix() != file:
                        initializers.append(dict(file=file, line=node.lineno,
                                                 spec=".".join(name[:length]),
                                                 target=str(initializer)))
                    directory = directory.parent

            if isinstance(node, ast.Import):
                for entry in node.names:
                    add(entry.name, find(entry.name))
                    if entry.name == "importlib":
                        dynamic.add((entry.asname or entry.name) + ".import_module")
            elif isinstance(node, ast.ImportFrom):
                spec = "." * node.level + (node.module or "")
                try:
                    base = importlib.util.resolve_name(spec, package)
                except ImportError:
                    continue
                parent = find(base, node.level)
                if node.module:
                    add(spec, parent)
                for entry in node.names:
                    submodule = find(f"{base}.{entry.name}", node.level)
                    if submodule:
                        add(spec + (("." if node.module else "") + entry.name), submodule)
                    elif not node.module:
                        add(spec + entry.name, parent)
                    if spec == "importlib" and entry.name == "import_module":
                        dynamic.add(entry.asname or entry.name)
            elif isinstance(node, ast.Call) and node.args and ast.unparse(node.func) in dynamic:
                arg = node.args[0]
                if isinstance(arg, ast.Constant) and isinstance(arg.value, str) and not arg.value.startswith("."):
                    add(arg.value, find(arg.value))
        roots_by_file[file] = [str(r) for r in tuple(added_roots) + roots]
    search_roots = {root for roots in roots_by_file.values() for root in roots}
    modules = {root: {} for root in sorted(search_roots)}
    for (root, name), file in lookup.items():
        if str(root) in modules:
            modules[str(root)][name] = file
    return dict(sites=sites, python_ancestor_sites=initializers, notes=notes,
                module_index=modules, python_roots=roots_by_file,
                file_packages=packages)


def line_count(repo, files):
    count = 0
    for path in files:
        content = (repo / path).read_bytes()
        if b"\0" not in content:
            count += content.count(b"\n") + bool(content and not content.endswith(b"\n"))
    return count


def build_reference(language, repo, sha, folder, scratch, node_module):
    tracked = []
    for entry in git(repo, "ls-tree", "-rz", sha).decode().split("\0"):
        if entry.startswith(("100644 ", "100755 ")):
            tracked.append(entry.split("\t", 1)[1])
    by_language = {lang: [p for p in tracked if PurePosixPath(p).suffix in extensions]
                   for lang, extensions in EXTENSIONS.items()}
    languages = ("Rust",) if language == "Rust" else ("Go", "Python", "JS/TS")
    sources = sorted(p for lang in languages for p in by_language[lang])
    truth = dict(sites=[], notes=[], methods={})
    success = language != "Rust"
    for lang in languages:
        if not by_language[lang]:
            continue
        try:
            if lang == "Go":
                cache = scratch / "gomodcache"
                goroot = Path(command(("go", "env", "GOROOT"), text=True).strip())
                go = goroot / "bin/go"
                proc = subprocess.run((go, "run", "./tools/archbench/gotruth", repo),
                                      input=json.dumps(tracked), capture_output=True, text=True,
                                      env=dict(ENV, GOMODCACHE=str(cache), GOTOOLCHAIN="local",
                                               PATH=str(go.parent) + os.pathsep + ENV["PATH"]),
                                      timeout=600, check=True)
                graph = json.loads(proc.stdout)
                method = "go list + go/parser"
                if not graph["file_packages"]:
                    graph.setdefault("notes", []).append("Go: no source files in a loadable module")
            elif lang == "Python":
                graph = python_graph(repo, by_language[lang], tracked)
                graph.pop("file_packages")
                method = "Python ast"
            elif lang == "JS/TS":
                proc = subprocess.run(("node", HERE / "accuracy_ts.cjs", repo, node_module),
                                      input=json.dumps(tracked), capture_output=True, text=True,
                                      env=ENV, timeout=600, check=True)
                graph = json.loads(proc.stdout)
                method = "TypeScript compiler API"
            else:
                graph = {}
                method = "source inventory only"
        except (subprocess.SubprocessError, ValueError) as exc:
            graph, method, success = {}, "reference failed", False
            truth["notes"].append(f"{lang}: {type(exc).__name__}")
            (folder / f"reference-{lang.replace('/', '-')}.stderr").write_text(
                getattr(exc, "stderr", "") or "")
        truth["methods"][lang] = method
        truth["notes"].extend(graph.pop("notes", None) or ())
        truth["sites"].extend(graph.pop("sites", None) or ())
        truth.update(graph)
    if not success:
        truth["sites"] = None
    truth.update(method=", ".join(truth["methods"].values()), files=sources,
                 lines=line_count(repo, sources), repository_files=len(tracked),
                 repository_lines=line_count(repo, tracked))
    write_json(folder / "reference.json", truth)
    return truth

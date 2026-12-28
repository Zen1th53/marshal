"""Read syntax only. Never import the project."""
import ast
import json
from pathlib import Path

root = Path("src/flask")
for file in sorted(root.rglob("*.py")):
    seen = set()
    for node in sorted(ast.walk(ast.parse(file.read_bytes())), key=lambda n: getattr(n, "lineno", 0)):
        def emit(kind, name):
            print(json.dumps([kind, file.as_posix(), str(name), str(node.lineno)]))

        if isinstance(node, (ast.FunctionDef, ast.AsyncFunctionDef)):
            emit("def", node.name)
        if isinstance(node, ast.Call):
            if isinstance(node.func, ast.Name):
                emit("call", node.func.id)
            elif isinstance(node.func, ast.Attribute):
                print(json.dumps(["call", file.as_posix(), node.func.attr, str(node.func.end_lineno)]))
        if isinstance(node, (ast.ImportFrom, ast.Import)):
            for alias in node.names:
                module = alias.name if isinstance(node, ast.Import) else node.module or ""
                if getattr(node, "level", 0):
                    base = file.parents[node.level-1]
                elif module.split(".")[0] == "flask":
                    base = root.parent
                else:
                    continue
                target = base.joinpath(*module.split("."))
                if target.is_dir():
                    child = target / alias.name
                    if isinstance(node, ast.ImportFrom) and (child / "__init__.py").is_file():
                        target = child / "__init__"
                    elif isinstance(node, ast.ImportFrom) and child.with_suffix(".py").is_file():
                        target = child
                    else:
                        target /= "__init__"
                target = target.with_suffix(".py")
                if target.is_file() and target != file and target not in seen:
                    emit("link", target)
                    seen.add(target)

#!/bin/sh
# Writes the Board's page as a folder that opens without Marshal, with recorded
# frames and a switcher in the corner: tools/showroom-export.sh <folder>
# With --single <file> it writes the same as one file, to send to a phone.
# See internal/webboard/page/showroom/README.md.
set -eu
single=
if [ "${1:-}" = --single ] && [ $# -eq 2 ]; then
  single=$2
  mkdir -p "$(dirname "$single")"
  shift
  tmp=$(mktemp -d)
  trap 'rm -rf "$tmp"' EXIT
  set -- "$tmp"
fi
[ $# -eq 1 ] || { echo "usage: $0 <folder> | --single <file>" >&2; exit 2; }
root=$(cd "$(dirname "$0")/.." && pwd -P)
mkdir -p "$1"
out=$(cd "$1" && pwd -P)
python3 -I - "$root/internal/webboard/page" "$out" "$single" <<'PY'
import json, pathlib, re, sys

page, out = map(pathlib.Path, sys.argv[1:3])
single = sys.argv[3]
# A page opened as a file has no server at "/" and cannot import modules, so
# addresses become relative and every module becomes a function.
dynamic = re.compile(r'(?<![\w.])import\((?=["\w])')
address = re.compile(r'"/(console-[\w-]+\.js)"')

def script(text):
    return address.sub(r'"./\1"', dynamic.sub("showroomImport(", text))

def module(name, text):
    text = re.sub(r'^import \{([^}]*)\} from "\./([\w-]+\.js)";', lambda m: "const {%s} = showroomModule(%s);" % (m[1].replace(" as ", ": "), json.dumps(m[2])), text, flags=re.M)
    text = re.sub(r'^import "\./([\w-]+\.js)";', r'showroomModule("\1");', text, flags=re.M)
    names = re.findall(r"^export (?:async )?(?:function|const|let|class) (\w+)", text, flags=re.M)
    text = script(re.sub(r"^export (?=async |function|const|let|class)", "", text, flags=re.M))
    if left := re.search(r"^(?:import|export)\b.*", text, flags=re.M):
        sys.exit(f"{name}: the export does not know {left[0]!r}")
    return "showroomModules[%s] = function (out) {\n\"use strict\";\n%s\nObject.assign(out, {%s});\n};\n" % (json.dumps(name), text, ", ".join(names))

for old in out.iterdir():
    if old.is_file() and old.suffix in (".html", ".css", ".js"):
        old.unlink()
modules = ["globalThis.showroomModules = {};\n"]
for f in sorted(page.iterdir()):
    if f.suffix == ".css":
        (out / f.name).write_text(f.read_text())
    elif f.suffix == ".js":
        text = f.read_text()
        if f.name != "app.js":
            modules.append(module(f.name, text))
        if not re.search(r"^export ", text, flags=re.M):
            (out / f.name).write_text(script(text))
(out / "showroom-modules.js").write_text("".join(modules))
order = json.loads((page / "showroom/order.json").read_text())
found = {f.stem.removeprefix("synthetic_"): f for f in (page / "showroom/states").glob("*.json")}
names = [n for n in order if n in found] + sorted(set(found) - set(order))
# "<" is escaped, so that no recorded text can end the script.
states = ",\n".join(found[n].read_text().strip().replace("<", "\\u003c") for n in names)
(out / "showroom-states.js").write_text("globalThis.showroomScenes = [\n" + states + "\n];\n")
(out / "showroom.js").write_text((page / "showroom/showroom.js").read_text())
# The separate review page, for its frame.
review = json.dumps((page / "../../architecturereview/review.html").read_text()).replace("<", "\\u003c")
(out / "showroom-review.js").write_text("globalThis.showroomReviewPage = " + review + ";\n")
html = (page / "index.html").read_text().replace('href="/', 'href="')
app = '<script src="/app.js" defer></script>'
if app not in html:
    sys.exit("index.html: app.js is not where the export expects it")
(out / "index.html").write_text(html.replace(app, "\n".join('<script src="%s"%s></script>' % x for x in (
    ("showroom-states.js", ""), ("showroom-modules.js", ""), ("showroom-review.js", ""), ("showroom.js", ""), ("app.js", " defer")))))
if single:
    text = (out / "index.html").read_text()
    code = lambda t: re.sub(r"</(?=script)", r"<\\/", t, flags=re.I).replace("<!--", r"<\!--")
    text = re.sub(r'<link rel="stylesheet" href="([^"]+)">', lambda m: "<style>\n" + (out / m[1]).read_text() + "</style>", text)
    linked = set(re.findall(r'href="([^"]+\.css)"', (out / "index.html").read_text()))
    rest = "".join(f.read_text() for f in sorted(out.glob("*.css")) if f.name not in linked)
    text = text.replace("</head>", "<style>\n" + rest + "</style>\n</head>", 1)
    # What the page loads later is kept as text and runs when it asks for it.
    later = {f.name: f.read_text() for f in sorted(out.glob("console-*.js"))}
    start = "globalThis.showroomScripts = " + json.dumps(later).replace("<", "\\u003c") + """;
Object.defineProperty(HTMLScriptElement.prototype, "src", {set(address) {
  this.textContent = showroomScripts[address.replace(/^.*\\//, "")] ?? "throw new Error('Not in this file.')";
  setTimeout(() => this.dispatchEvent(new Event("load")));
}});
// Every style is in the file already.
Object.defineProperty(HTMLLinkElement.prototype, "href", {set() { setTimeout(() => this.dispatchEvent(new Event("load"))); }});
"""
    last = "<script>\n" + code((out / "app.js").read_text()) + "</script>\n</body>"
    text = text.replace('<script src="app.js" defer></script>', "<script>\n" + start + "</script>")
    text = re.sub(r'<script src="([^"]+)"></script>', lambda m: "<script>\n" + code((out / m[1]).read_text()) + "</script>", text)
    if text.count("</body>") != 1:
        sys.exit("index.html: the end of the page is not where the export expects it")
    text = text.replace("</body>", last)
    if left := re.search(r'<(?:script|link|img|iframe)[^>]*\s(?:src|href)="(?!data:)[^"]*"', re.sub(r"<script>.*?</script>", "", text, flags=re.S)):
        sys.exit(f"the single file still needs {left[0]!r}")
    pathlib.Path(single).write_text(text)
    print(f"{single}: {len(names)} scenes, one file of {len(text.encode()) / 1024:.0f} KB")
    sys.exit()
size = sum(f.stat().st_size for f in out.iterdir() if f.is_file())
print(f"{out}/index.html: {len(names)} scenes, {size / 1024:.0f} KB")
PY

package archconform

import (
	"strings"
	"testing"

	"github.com/Zen1th53/marshal/internal/projectcontext"
)

func specs(file, text string) string {
	targets, _, _ := readImports(file, text, GoModules{"example.com/shop": "."})
	var out []string
	for _, t := range targets {
		out = append(out, t.spec)
	}
	return strings.Join(out, " ")
}

// An import named only in a comment or a string is not an import; a real
// import after a tricky literal is still found. A masking bug that hid a real
// import would let an undeclared use through, so both directions are pinned.
func TestImportsIgnoreCommentsAndStrings(t *testing.T) {
	cases := []struct{ file, text, want string }{
		{"web/a.ts", "// import x from '../hidden'\n/* require('../block') */\nimport y from '../real'\n", "../real"},
		{"web/a.ts", "const s = \"import x from '../in-string'\"\nconst t = 'require(\"../in-single\")'\nimport z from \"../after\"\n", "../after"},
		{"web/a.ts", "const u = `import a from '../in-template' ${b + `nested ${c}`}`\nexport { d } from '../reexport'\n", "../reexport"},
		{"web/a.ts", "const url = \"http://example.com\" // trailing\nconst r = /\"[^\"]*\"/g\nconst q = require('../after-regex')\n", "../after-regex"},
		{"web/a.ts", "const half = total / 2; const other = '../not' / 3\nimport w from '../after-division'\n", "../after-division"},
		{"web/a.ts", "import {\n  a,\n  b,\n} from '../multi-line'\nimport type { C } from \"../typed\"\nawait import('../dynamic')\n", "../multi-line ../typed ../dynamic"},
		{"web/a.ts", "const s = '\\'' + \"import x from '../escaped'\"\nimport e from '../real-after-escape'\n", "../real-after-escape"},
		{"web/a.vue", "<template><p>Don't import x from '../markup'</p></template>\n<script setup>\nimport Real from '../real'\n// import Hidden from '../hidden'\n</script>\n", "../real"},
		{"pkg/a.py", "# from internal.hidden import x\nimport os, internal.api.client as c\ns = \"\"\"\nfrom internal.docstring import y\nimport internal.docstring2\n\"\"\"\nt = 'from internal.single import z'\nfrom internal.store import db\n", "internal.store internal.store.db os internal.api.client"},
		{"pkg/a.py", "x = r'\\'' ; y = '#'\nfrom .sibling import q  # import internal.comment\n", ".sibling .sibling.q"},
		{"pkg/b.py", "from __future__ import annotations; import internal.after_semicolon  # noqa\ntry: import internal.after_colon\nexcept ImportError: pass\nd = {'k': 'v'}; s = 'x; import internal.hidden'\n", "__future__ __future__.annotations internal.after_semicolon internal.after_colon"},
		{"web/a.tsx", "export const A = () => <p>Don't panic, it's fine</p>\nimport b from '../after-jsx-text'\n", "../after-jsx-text"},
		{"web/A.TSX", "import b from '../upper-case-extension'\n", "../upper-case-extension"},
		{"web/a.svelte", "<script>\nimport Real from './real.svelte'\n/* import Hidden from './hidden' */\n</script>\n<p>import Markup from './markup'</p>\n", "./real.svelte"},
		{"web/a.js", "setup(); import \"../store/setup.js\";\nif (x) { import '../in-block' }\n", "../store/setup.js ../in-block"},
		{"pkg/c.py", "from . import store, api as a\nfrom .. import (\n  db,  # the database\n  cache as c,\n)\nfrom .x import *\n", ". .store .api .. ..db ..cache .x"},
		{"cmd/a.go", "package main\n\n// import \"example.com/shop/internal/hidden\"\nimport (\n\t\"fmt\"\n\tapi \"example.com/shop/internal/api\"\n)\n\nconst s = `import \"example.com/shop/internal/raw\"`\nvar r = '\"'\n", "example.com/shop/internal/api"},
	}
	for _, c := range cases {
		if got := specs(c.file, c.text); got != c.want {
			t.Errorf("%s %q\n got  %q\n want %q", c.file, c.text, got, c.want)
		}
	}
}

// Masking keeps every offset and line break, so a specifier is read back
// from the original text at the same place.
func TestMaskKeepsOffsets(t *testing.T) {
	for _, src := range []string{"a = '1'\n// c\nb = `x${y}z`\n", "s = \"\"\"\nq\n\"\"\" # c\n", "const r = /a\\/b/; x\n"} {
		js, _ := maskJS(src)
		py, _ := maskPythonSymbols(src)
		for _, masked := range []string{js, py} {
			if len(masked) != len(src) || strings.Count(masked, "\n") != strings.Count(src, "\n") {
				t.Fatalf("mask moved offsets: %q -> %q", src, masked)
			}
		}
	}
}

func TestGoImportParseFailureIsUnknown(t *testing.T) {
	_, problem, _ := readImports("cmd/a.go", "package main\nimport (\n\t\"example.com/shop/internal/api\"\n", GoModules{"example.com/shop": "."})
	if problem == nil || problem.Kind != KindUnparsed {
		t.Fatalf("problem = %+v", problem)
	}
	if _, problem, _ = readImports("cmd/a.go", "package main\n", nil); problem == nil || problem.Kind != KindNoGoModule {
		t.Fatalf("problem = %+v", problem)
	}
}

func TestGoModulesResolveByLongestPrefix(t *testing.T) {
	g := GoModules{"example.com/shop": ".", "example.com/shop/tools": "tools", "example.com/other": "third/other"}
	for spec, want := range map[string]string{
		"example.com/shop/internal/api": "internal/api",
		"example.com/shop/tools/gen":    "tools/gen",
		"example.com/other/pkg":         "third/other/pkg",
		"example.com/shop":              ".",
	} {
		if got, ok := g.resolve(spec); !ok || got != want {
			t.Errorf("resolve(%s) = %q %v, want %q", spec, got, ok, want)
		}
	}
	if _, ok := g.resolve("example.com/shopping/x"); ok {
		t.Fatal("a module path matched a longer name")
	}
}

// A comment, template literal or triple-quoted string that never ends hides
// the rest of the file, so the file is reported as unparsed, never as a file
// whose imports were all read.
func TestUnterminatedLiteralIsUnparsed(t *testing.T) {
	for file, text := range map[string]string{
		"web/a.ts":  "import a from '../a'\n/* never closed\nimport b from '../b'\n",
		"web/b.ts":  "const t = `never closed\nimport b from '../b'\n",
		"web/c.ts":  "const t = `${ never closed\n",
		"web/d.vue": "<script>\nconst t = `open\n</script>\n",
		"pkg/a.py":  "s = \"\"\"never closed\nfrom internal.store import db\n",
		"pkg/b.py":  "s = '''never closed\n",
	} {
		if _, problem, _ := readImports(file, text, nil); problem == nil || problem.Kind != KindUnparsed {
			t.Errorf("%s: problem = %+v", file, problem)
		}
	}
}

// Masking never panics and never moves an offset, whatever prefix of a
// source file it is given.
func TestMaskTruncatedInputs(t *testing.T) {
	src := "import a from '../a' // c\nconst s = \"x\\\"y\" + `t${u + `v${w}`}` + /re[/]x/g\n/* b */ r = 'q'\ns = \"\"\"doc\nmore\"\"\" # c\nx = r'\\'' \n<script>\n</script>\n"
	for i := 0; i <= len(src); i++ {
		prefix := src[:i]
		js, _ := maskJS(prefix)
		py, _ := maskPythonSymbols(prefix)
		vue, _ := maskScripts(prefix)
		for _, masked := range []string{js, py, vue} {
			if len(masked) != len(prefix) || strings.Count(masked, "\n") != strings.Count(prefix, "\n") {
				t.Fatalf("prefix %d: %q -> %q", i, prefix, masked)
			}
		}
	}
}

// A character whose lowercase form is longer in UTF-8 ('Ⱥ' is two bytes,
// 'ⱥ' three) must not shift where a <script> block is found, or the
// component is read at the wrong place (and once the shift passes the end of
// the file, the check panics).
func TestMaskScriptsKeepsOffsetsWithLongerLowercase(t *testing.T) {
	text := "<template><p>" + strings.Repeat("Ⱥ", 400) + "</p></template>\n<script>\nimport Store from '../store/s.js'\n</script>\n"
	if got := specs("web/a.vue", text); got != "../store/s.js" {
		t.Fatalf("got %q, want the script's import", got)
	}
	tail := "<script>\nimport A from './a'\n</script>" + strings.Repeat("Ⱥ", 50)
	if got := specs("web/b.svelte", tail); got != "./a" {
		t.Fatalf("got %q, want ./a", got)
	}
}

// A relative Python import of a module by name reaches the module's file,
// so a use of a part declared by that file is not lost.
func TestPythonFromDotImportReachesTheModule(t *testing.T) {
	c := projectcontext.Contract{ExplicitDependencies: true, Components: []projectcontext.Component{
		{ID: "app", Paths: []string{"pkg/app.py"}},
		{ID: "store", Paths: []string{"pkg/store.py"}},
	}}
	findings, _ := CheckFilesIn(NewMap(c), []string{"pkg/app.py"}, nil, Resolution{}, func(string) (string, bool) { return "from . import store\n", true })
	if len(findings) != 1 || findings[0].Kind != KindUndeclaredDependency || findings[0].Uses != "store" {
		t.Fatalf("findings = %+v, want app's undeclared use of store", findings)
	}
}

package archconform

import (
	"strings"
	"testing"
)

func specs(file, text string) string {
	targets, _ := imports(file, text, GoModules{"example.com/shop": "."})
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
		{"pkg/a.py", "# from internal.hidden import x\nimport os, internal.api.client as c\ns = \"\"\"\nfrom internal.docstring import y\nimport internal.docstring2\n\"\"\"\nt = 'from internal.single import z'\nfrom internal.store import db\n", "internal.store os internal.api.client"},
		{"pkg/a.py", "x = r'\\'' ; y = '#'\nfrom .sibling import q  # import internal.comment\n", ".sibling"},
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
		for _, masked := range []string{maskJS(src), maskPython(src)} {
			if len(masked) != len(src) || strings.Count(masked, "\n") != strings.Count(src, "\n") {
				t.Fatalf("mask moved offsets: %q -> %q", src, masked)
			}
		}
	}
}

func TestGoImportParseFailureIsUnknown(t *testing.T) {
	_, problem := imports("cmd/a.go", "package main\nimport (\n\t\"example.com/shop/internal/api\"\n", GoModules{"example.com/shop": "."})
	if problem == nil || problem.Kind != KindUnparsed {
		t.Fatalf("problem = %+v", problem)
	}
	if _, problem = imports("cmd/a.go", "package main\n", nil); problem == nil || problem.Kind != KindNoGoModule {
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

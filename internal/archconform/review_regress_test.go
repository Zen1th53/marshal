package archconform

import (
	"strings"
	"testing"
	"time"

	"github.com/Zen1th53/marshal/internal/projectcontext"
)

func twoParts(a, b string) projectcontext.Contract {
	return projectcontext.Contract{ID: "c", Revision: 1, ExplicitDependencies: true, Components: []projectcontext.Component{
		{ID: "a", Paths: []string{a}},
		{ID: "b", Paths: []string{b}},
	}}
}

func checkTree(t *testing.T, c projectcontext.Contract, files map[string]string) Report {
	t.Helper()
	r, err := CheckTree(c, memoryTree(files))
	if err != nil {
		t.Fatal(err)
	}
	return r
}

// A JSX closing tag, a self-closing tag after an expression and a division
// after "}" are not regular expressions, so the import after them on the
// same line is still read.
func TestJSXAndDivisionDoNotHideImports(t *testing.T) {
	for file, text := range map[string]string{
		"a/x.tsx": "const A = () => <div></div>; const L = lazy(() => import('../b/b'));\n",
		"a/y.tsx": "const A = () => <Foo {...p} />; const L = lazy(() => import('../b/b'));\n",
		"a/x.js":  "x = {} / 2; require('../b/b'); y = 1 / 3\n",
	} {
		targets, problem := imports(file, text, nil)
		if len(targets) != 1 || targets[0].spec != "../b/b" || problem != nil {
			t.Errorf("%s: targets %+v problem %+v", file, targets, problem)
		}
	}
}

// When text the masking only guessed to be a regular expression or a string
// hides a relative import, the file is undecided, never read as having none.
func TestGuessedLiteralHidingAnImportIsUnparsed(t *testing.T) {
	for file, text := range map[string]string{
		"a/x.tsx": "const A = () => <p>Don't</p>; const L = lazy(() => import('../b/b'));\n",
		"a/x.js":  "const of = 4; z = of / 2; require('../b/b'); y = 1 / 3\n",
	} {
		_, problem := imports(file, text, nil)
		if problem == nil || problem.Kind != KindUnparsed || !strings.Contains(problem.Reason, "../b/b") {
			t.Errorf("%s: problem = %+v", file, problem)
		}
	}
	// A real regular expression with nothing import-like in it stays clean.
	if _, problem := imports("a/z.ts", "const r = /\"[^\"]*\"/g; import w from '../after'\n", nil); problem != nil {
		t.Errorf("clean regex: problem = %+v", problem)
	}
}

// One long run of identifier bytes (the file size limit is 512 KiB) is
// masked in linear time.
func TestMaskJSLongIdentifierIsLinear(t *testing.T) {
	for _, run := range []string{strings.Repeat("a", 512<<10), strings.Repeat("é", 256<<10)} {
		start := time.Now()
		masked, _ := maskJS(run)
		if len(masked) != len(run) {
			t.Fatal("offsets moved")
		}
		if d := time.Since(start); d > 2*time.Second {
			t.Fatalf("masking a %d-byte identifier took %s", len(run), d)
		}
	}
}

// A Python absolute import is a use of a part only when the tree holds it as
// a module or a regular package: a standard-library module that shares a
// part's directory name is not drift, at the gates or in the whole tree.
func TestPythonStdlibNameIsNotAPartUse(t *testing.T) {
	c := projectcontext.Contract{ID: "c", Revision: 1, ExplicitDependencies: true, Components: []projectcontext.Component{
		{ID: "api", Paths: []string{"api"}},
		{ID: "platform", Paths: []string{"platform"}},
		{ID: "types", Paths: []string{"types"}},
	}}
	files := map[string]string{
		"api/app.py":         "import platform\nimport types\nimport http.client\n",
		"platform/deploy.py": "X = 1\n",
		"types/index.ts":     "export const t = 1\n",
	}
	m := NewMap(c)
	var names []string
	for f := range files {
		names = append(names, f)
	}
	findings, _ := CheckFilesIn(m, []string{"api/app.py"}, nil, Resolution{Python: NewPythonLayout(names)}, source(files))
	if len(findings) != 0 {
		t.Fatalf("gate findings: %s", kinds(findings))
	}
	r := checkTree(t, c, files)
	if r.Status == Drifted || len(r.Findings) != 0 {
		t.Fatalf("tree %s: %+v", r.Status, r.Findings)
	}
	// A namespace package below the top level is a use.
	ns := map[string]string{"internal/api/h.py": "", "internal/store/s.py": "from internal import api\n"}
	nsContract := twoParts("internal/store", "internal/api")
	findings, _ = CheckFilesIn(NewMap(nsContract), []string{"internal/store/s.py"}, nil, Resolution{Python: NewPythonLayout([]string{"internal/api/h.py", "internal/store/s.py"})}, source(ns))
	if kinds(findings) != "undeclared_dependency:internal/store/s.py:b" {
		t.Fatalf("namespace package: %s", kinds(findings))
	}
	// A regular package of the tree is still a use.
	files["platform/__init__.py"] = ""
	names = append(names, "platform/__init__.py")
	findings, _ = CheckFilesIn(m, []string{"api/app.py"}, nil, Resolution{Python: NewPythonLayout(names)}, source(files))
	if kinds(findings) != "undeclared_dependency:api/app.py:platform" {
		t.Fatalf("regular package: %s", kinds(findings))
	}
}

// Imports that name the project's own code in ways Marshal does not resolve
// keep the tree PARTIAL, never VERIFIED: a base URL, a path alias of a nested
// tsconfig, a workspace package, a Python package below a sub-directory, and
// a backslash-continued Python import (which is resolved).
func TestUnresolvedOwnImportsKeepTreePartial(t *testing.T) {
	cases := []struct {
		name  string
		a, b  string
		files map[string]string
		want  Status
	}{
		{"base url", "src/a", "src/b", map[string]string{
			"tsconfig.json": `{"compilerOptions":{"baseUrl":"./src"}}`,
			"src/a/x.ts":    "import {y} from 'b/y'\n",
			"src/b/y.ts":    "export const y = 1\n",
		}, Partial},
		{"nested alias", "apps/web/src/a", "apps/web/src/b", map[string]string{
			"apps/web/tsconfig.json": `{"compilerOptions":{"paths":{"@/*":["./src/*"]}}}`,
			"apps/web/src/a/x.ts":    "import {y} from '@/b/y'\n",
			"apps/web/src/b/y.ts":    "export const y = 1\n",
		}, Partial},
		{"workspace package", "packages/a", "packages/b", map[string]string{
			"packages/a/x.ts":         "import {y} from '@acme/b'\n",
			"packages/b/package.json": `{"name":"@acme/b"}`,
			"packages/b/index.ts":     "export const y = 1\n",
		}, Partial},
		{"python sub-root", "backend/app/a", "backend/app/b", map[string]string{
			"backend/app/a/x.py": "from app.b.y import y\n",
			"backend/app/b/y.py": "y = 1\n",
		}, Partial},
		{"python continuation", "src/a", "src/b", map[string]string{
			"src/a/x.py":        "from src.b \\\n    import y\n",
			"src/b/y.py":        "y = 1\n",
			"src/b/__init__.py": "",
		}, Drifted},
	}
	for _, tc := range cases {
		r := checkTree(t, twoParts(tc.a, tc.b), tc.files)
		if r.Status != tc.want {
			t.Errorf("%s: status %s, findings %+v, unknown %+v", tc.name, r.Status, r.Findings, r.Unknown)
		}
	}
	// A package that is not the project's own stays a package import.
	r := checkTree(t, twoParts("src/a", "src/b"), map[string]string{
		"tsconfig.json": `{"compilerOptions":{"baseUrl":"./src"}}`,
		"src/a/x.ts":    "import React from 'react'\n",
		"src/b/y.ts":    "export const y = 1\n",
	})
	if r.Status != Verified {
		t.Errorf("package import: %s %+v", r.Status, r.Unknown)
	}
}

// Source under a directory the ownership rule skips by a name that can hold
// real code (build, dist, third_party, dot-directories) is counted and keeps
// the tree PARTIAL; where a part owns it, its imports are still read.
func TestSkippedDirectorySourceIsNotVerifiedByOmission(t *testing.T) {
	r := checkTree(t, twoParts("internal/a", "internal/b"), map[string]string{
		"go.mod":                  "module example.com/m\n",
		"internal/a/a.go":         "package a\n",
		"internal/b/b.go":         "package b\n",
		"internal/a/build/x.go":   "package build\n\nimport _ \"example.com/m/internal/b\"\n",
		"cmd/build/main.go":       "package main\n\nimport _ \"example.com/m/internal/b\"\n",
		"internal/a/dist/y.ts":    "import '../../b/b'\n",
		"vendor/example.org/v.go": "package v\n",
	})
	if r.Status != Drifted || r.SkippedSource != 3 || r.UnknownCounts[KindSkippedSource] != 1 {
		t.Fatalf("status %s skipped %d findings %+v unknown %+v", r.Status, r.SkippedSource, r.Findings, r.Unknown)
	}
	got := kinds(r.Findings)
	if !strings.Contains(got, "undeclared_dependency:internal/a/build/x.go:b") || !strings.Contains(got, "undeclared_dependency:internal/a/dist/y.ts:b") {
		t.Fatalf("findings %s", got)
	}
	if r.InScope != 2 {
		t.Fatalf("in scope %d", r.InScope)
	}
	// Skipped source alone keeps the tree PARTIAL.
	r = checkTree(t, twoParts("internal/a", "internal/b"), map[string]string{
		"go.mod":            "module example.com/m\n",
		"internal/a/a.go":   "package a\n",
		"internal/b/b.go":   "package b\n",
		"cmd/build/main.go": "package main\n",
	})
	if r.Status != Partial || r.SkippedSource != 1 {
		t.Fatalf("status %s skipped %d", r.Status, r.SkippedSource)
	}
	for p, want := range map[string]bool{"a/build/x.go": true, ".storybook/main.ts": true, "vendor/x/build/y.go": false, "node_modules/p/i.js": false, "a/x.go": false, "dist/readme.md": false} {
		if SkippedSource(p) != want {
			t.Errorf("SkippedSource(%s) != %v", p, want)
		}
	}
}

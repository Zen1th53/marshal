package archconform

import (
	"fmt"
	"strings"
	"testing"

	"github.com/Zen1th53/marshal/internal/projectcontext"
)

func memoryTree(files map[string]string, unreadable ...string) Tree {
	var names []string
	for f := range files {
		names = append(names, f)
	}
	skip := map[string]bool{}
	for _, f := range unreadable {
		skip[f] = true
	}
	return Tree{Commit: "c0ffee", Files: names, Read: func(paths []string) (map[string]string, error) {
		out := map[string]string{}
		for _, p := range paths {
			if text, ok := files[p]; ok && !skip[p] {
				out[p] = text
			}
		}
		return out, nil
	}}
}

func shopContract(explicit bool) projectcontext.Contract {
	return projectcontext.Contract{ID: "shop", Revision: 2, ExplicitDependencies: explicit, Components: []projectcontext.Component{
		{ID: "api", Paths: []string{"internal/api"}},
		{ID: "store", Paths: []string{"internal/store"}},
	}}
}

func shopFiles() map[string]string {
	return map[string]string{
		"go.mod":              "module example.com/shop // the shop\n\ngo 1.26\n",
		"README.md":           "# shop\n",
		"internal/api/h.go":   "package api\n\n// import \"example.com/shop/internal/store\" is not used here\nvar s = \"example.com/shop/internal/store\"\n",
		"internal/store/s.go": "package store\n",
	}
}

func TestCheckTreeVerifiedOnlyWithEveryRuleDecided(t *testing.T) {
	r, err := CheckTree(shopContract(true), memoryTree(shopFiles()))
	if err != nil {
		t.Fatal(err)
	}
	if r.Status != Verified || r.InScope != 2 || r.Checked != 2 || r.UnownedOther != 2 || len(r.Findings)+len(r.Unknown) != 0 {
		t.Fatalf("report = %+v", r)
	}
}

// An explicit empty allow-list means zero edges: a cross-part import fails.
// The same import under a legacy contract with no dependency is undecided,
// never a pass.
func TestCheckTreeEmptyDependencyListMeansNoEdge(t *testing.T) {
	files := shopFiles()
	files["internal/api/h.go"] = "package api\n\nimport \"example.com/shop/internal/store\"\n\nvar _ = store.X\n"
	r, _ := CheckTree(shopContract(true), memoryTree(files))
	if r.Status != Drifted || len(r.Findings) != 1 || r.Findings[0].Kind != KindUndeclaredDependency || r.Findings[0].Uses != "store" {
		t.Fatalf("explicit contract report = %+v", r)
	}
	r, _ = CheckTree(shopContract(false), memoryTree(files))
	if r.Status != Partial || len(r.Findings) != 0 || r.UnknownCounts[KindLegacyDependencies] != 1 || r.UnknownCounts[KindUndeclaredDependency] != 1 {
		t.Fatalf("legacy contract report = %+v", r)
	}
	// A legacy contract with no observed edge holds under either reading.
	r, _ = CheckTree(shopContract(false), memoryTree(shopFiles()))
	if r.Status != Verified {
		t.Fatalf("legacy contract without edges = %+v", r)
	}
}

// Every reason a rule cannot be decided keeps the tree PARTIAL: an unread
// file, an unparsed import section, a language without an import reader, a
// part with no file and an anchor that names no file.
func TestCheckTreeUnknownIsNeverAPass(t *testing.T) {
	cases := map[string]func(c *projectcontext.Contract, files map[string]string) []string{
		KindUnread: func(_ *projectcontext.Contract, files map[string]string) []string {
			return []string{"internal/store/s.go"}
		},
		KindUnparsed: func(_ *projectcontext.Contract, files map[string]string) []string {
			files["internal/store/s.go"] = "package store\nimport (\n"
			return nil
		},
		KindNoAdapter: func(_ *projectcontext.Contract, files map[string]string) []string {
			files["internal/store/native.rs"] = "use crate::api;\n"
			return nil
		},
		KindUnimplemented: func(c *projectcontext.Contract, _ map[string]string) []string {
			c.Components = append(c.Components, projectcontext.Component{ID: "billing", Paths: []string{"billing"}})
			return nil
		},
		KindUnverifiedAnchor: func(c *projectcontext.Contract, _ map[string]string) []string {
			c.SourceAnchors = []string{"Store keeps orders"}
			return nil
		},
		KindNoGoModule: func(_ *projectcontext.Contract, files map[string]string) []string {
			delete(files, "go.mod")
			return nil
		},
	}
	// Go source outside every module of the tree is undecided too, even
	// when another (nested) module exists.
	cases[KindNoGoModule+" outside the nested module"] = func(_ *projectcontext.Contract, files map[string]string) []string {
		delete(files, "go.mod")
		files["internal/store/go.mod"] = "module example.com/store\n"
		return nil
	}
	for kind, inject := range cases {
		c, files := shopContract(true), shopFiles()
		unreadable := inject(&c, files)
		r, err := CheckTree(c, memoryTree(files, unreadable...))
		if err != nil {
			t.Fatal(err)
		}
		if r.Status != Partial || r.UnknownCounts[strings.Fields(kind)[0]] == 0 {
			t.Errorf("%s: status %s, unknown %v", kind, r.Status, r.UnknownCounts)
		}
	}
}

func TestCheckTreeFailures(t *testing.T) {
	c, files := shopContract(true), shopFiles()
	files["cmd/tool/main.go"] = "package main\n"            // unowned source
	files["vendor/x/y.go"] = "package y\n"                  // vendored: not held to ownership
	files["docs/guide.md"] = "guide\n"                      // documentation: counted only
	files["internal/api/testdata/t.go"] = "package broken(" // fixture: never read
	c.SourceAnchors = []string{"internal/store/s.go:1 package store", "internal/store/s.go:9 past the end", "internal/gone.go:1 deleted"}
	r, err := CheckTree(c, memoryTree(files))
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, f := range r.Findings {
		got = append(got, f.Kind+":"+f.File)
	}
	want := "unowned:cmd/tool/main.go missing_anchor:internal/store/s.go:9 past the end missing_anchor:internal/gone.go:1 deleted"
	if r.Status != Drifted || strings.Join(got, " ") != want || r.UnownedOther != 4 {
		t.Fatalf("findings %q, report %+v", strings.Join(got, " "), r)
	}
}

// The check never stops at a file count: every file is read, in chunks.
func TestCheckTreeHasNoFileCap(t *testing.T) {
	files := shopFiles()
	for i := 0; i < 4100; i++ {
		files[fmt.Sprintf("internal/store/gen%04d.go", i)] = "package store\n"
	}
	files["internal/store/gen4099.go"] = "package store\n\nimport \"example.com/shop/internal/api\"\n\nvar _ = api.Y\n"
	calls := 0
	tree := memoryTree(files)
	read := tree.Read
	tree.Read = func(paths []string) (map[string]string, error) {
		calls++
		if len(paths) > ReadChunk {
			t.Fatalf("read %d files at once", len(paths))
		}
		return read(paths)
	}
	r, err := CheckTree(shopContract(true), tree)
	if err != nil {
		t.Fatal(err)
	}
	if r.Checked != 4102 || r.Status != Drifted || len(r.Findings) != 1 || r.Findings[0].File != "internal/store/gen4099.go" || calls < 9 {
		t.Fatalf("checked %d, calls %d, findings %+v", r.Checked, calls, r.Findings)
	}
}

func TestParseCite(t *testing.T) {
	for ref, want := range map[string]Cite{
		"calc.py:2":            {Path: "calc.py", Start: 2, End: 2},
		"pkg/x.go:10-14":       {Path: "pkg/x.go", Start: 10, End: 14},
		"internal/api/h.go":    {Path: "internal/api/h.go"},
		"Makefile:3":           {},
		"src/Makefile:3":       {Path: "src/Makefile", Start: 3, End: 3},
		"Store":                {},
		"v1.2":                 {},
		"x.go:0":               {},
		"x.go:5-2":             {},
		"../etc/passwd:1":      {},
		"workspace:tree":       {},
		"evidence:check":       {},
		"bundle-entry:a:b":     {},
		"internal/api/":        {},
		"pkg/../secret.go:1":   {},
		"/etc/x.go:1":          {},
		"calc.go:1-4 package":  {},
		"calc.go:1-4, package": {},
	} {
		got, ok := ParseCite(ref)
		if ok != (want.Path != "") || got != want {
			t.Errorf("ParseCite(%q) = %+v %v, want %+v", ref, got, ok, want)
		}
	}
	if c, ok := AnchorCite("calc.go:1-4, package calc"); !ok || c.Path != "calc.go" || c.End != 4 {
		t.Fatalf("anchor cite = %+v %v", c, ok)
	}
	c, _ := ParseCite("a.go:3")
	for text, want := range map[string]bool{"1\n2\n3\n": true, "1\n2\n3": true, "1\n2\n": false, "": false} {
		if (c.Resolve(text, true) == "") != want {
			t.Errorf("Resolve(%q) = %q", text, c.Resolve(text, true))
		}
	}
	if c.Resolve("1\n2\n3\n", false) == "" {
		t.Fatal("a missing file resolved")
	}
}

// Imports that may name the project's own code but that Marshal does not
// resolve yet (a tsconfig path alias, a base-URL path, a Python src layout)
// keep the tree PARTIAL instead of passing as if they named nothing. A
// package import is not one of them, and the gates' CheckFiles never sees
// them.
func TestCheckTreeMarksUnresolvedOwnImports(t *testing.T) {
	c := projectcontext.Contract{ID: "web", Revision: 1, ExplicitDependencies: true, Components: []projectcontext.Component{
		{ID: "ui", Paths: []string{"src/ui"}},
		{ID: "store", Paths: []string{"src/store"}},
		{ID: "app", Paths: []string{"lib/app"}},
		{ID: "models", Paths: []string{"lib/models"}},
	}}
	base := map[string]string{
		"tsconfig.json":          "{\n  // comment\n  \"compilerOptions\": {\"baseUrl\": \".\", \"paths\": {\"@/*\": [\"src/*\"],},},\n}\n",
		"src/store/s.ts":         "export const s = 1\n",
		"lib/models/__init__.py": "",
		"lib/app/main.py":        "import os\n",
		"src/ui/plain.ts":        "import React from 'react'\nimport fp from 'lodash/fp'\nexport const p = 1\n",
		"lib/models/orders.py":   "X = 1\n",
		"src/ui/relative_ok.ts":  "import { s } from '../store/s'\n",
	}
	cases := map[string]map[string]string{
		"alias":      {"src/ui/a.ts": "import { s } from '@/store/s'\n"},
		"base url":   {"src/ui/b.ts": "import { s } from 'src/store/s'\n"},
		"src layout": {"lib/app/run.py": "import models.orders\n"},
	}
	clean, err := CheckTree(c, memoryTree(base))
	if err != nil {
		t.Fatal(err)
	}
	if clean.UnknownCounts[KindUnresolvedImport] != 0 {
		t.Fatalf("package imports marked unresolved: %+v", clean.Unknown)
	}
	for name, add := range cases {
		files := map[string]string{}
		for k, v := range base {
			files[k] = v
		}
		for k, v := range add {
			files[k] = v
		}
		r, err := CheckTree(c, memoryTree(files))
		if err != nil {
			t.Fatal(err)
		}
		if r.UnknownCounts[KindUnresolvedImport] != 1 || r.Status == Verified {
			t.Errorf("%s: status %s, unknown %+v", name, r.Status, r.Unknown)
		}
		var file string
		for k := range add {
			file = k
		}
		if _, unknowns := CheckFilesIn(NewMap(c), []string{file}, nil, Resolution{}, source(files)); len(unknowns) != 0 {
			t.Errorf("%s: the gates' check marked it: %+v", name, unknowns)
		}
	}
}

package archconform

import (
	"strings"
	"testing"
)

// A Go file is read whatever its build constraint; the constraint labels
// the uses found in it, from the file name and from the header.
func TestGoConstraintLabelsTheUse(t *testing.T) {
	for _, c := range []struct{ file, text, want string }{
		{"store/open.go", "package store\n", ""},
		{"store/open_linux.go", "package store\n", "linux"},
		{"store/open_linux_arm64_test.go", "package store\n", "linux && arm64"},
		{"store/open_arm64.go", "package store\n", "arm64"},
		// A name with nothing before the constraint is an ordinary name.
		{"store/linux.go", "package store\n", ""},
		{"store/open_helper.go", "package store\n", ""},
		{"store/open.go", "// Copyright\n\n//go:build cgo && !windows\n\npackage store\n", "cgo && !windows"},
		{"store/open_windows.go", "//go:build cgo\n\npackage store\n", "windows && cgo"},
		// A term the name and the header both say is said once.
		{"store/open_linux.go", "//go:build linux\n\npackage store\n", "linux"},
		{"store/open_linux.go", "//go:build linux && (cgo || purego)\n\npackage store\n", "linux && (cgo || purego)"},
		{"store/open.go", "// +build linux darwin\n// +build amd64\n\npackage store\n", "(linux || darwin) && amd64"},
		// A comment right above the package clause is its documentation.
		{"store/open.go", "// +build ignore\npackage store\n", ""},
		{"store/open.go", "/* licence\n   text */\n//go:build ignore\n\npackage store\n", "ignore"},
		// A constraint after the package clause is only a comment.
		{"store/open.go", "package store\n\n//go:build linux\n", ""},
		{"store/open.go", "/* doc */ package store\n\n//go:build linux\n", ""},
		// The name is read up to its first dot.
		{"store/open_linux.pb.go", "package store\n", "linux"},
		{"store/zz_generated.deepcopy.go", "package store\n", ""},
		// A //go:build line counts after a block comment; a // +build line
		// does not, and neither does one inside a block comment.
		{"store/open.go", "/* licence */\n\n//go:build linux\n\npackage store\n", "linux"},
		{"store/open.go", "/* licence */\n\n// +build linux\n\npackage store\n", ""},
		{"store/open.go", "/*\n//go:build linux\n*/\n\npackage store\n", ""},
		// //go:build decides alone when both forms are present.
		{"store/open.go", "//go:build linux || darwin\n// +build linux darwin\n\npackage store\n", "linux || darwin"},
		{"store/open.go", "// +build linux,cgo !windows\n\npackage store\n", "(linux && cgo) || !windows"},
	} {
		if got, err := goConstraint(c.file, c.text); got != c.want || err != nil {
			t.Errorf("%s %q: constraint = %q, error = %v, want %q", c.file, c.text, got, err, c.want)
		}
	}
	files := map[string]string{
		"go.mod":                      "module example.com/shop\n\ngo 1.22\n",
		"internal/api/h.go":           "package api\n\nvar Y = 1\n",
		"internal/store/s.go":         "package store\n",
		"internal/store/s_windows.go": "//go:build ignore\n\npackage store\n\nimport \"example.com/shop/internal/api\"\n\nvar _ = api.Y\n",
	}
	r := exactReport(t, compiled(part("api", "internal/api"), part("store", "internal/store")), files)
	if len(r.Edges) != 1 || r.Edges[0].File != "internal/store/s_windows.go" || r.Edges[0].Constraint != "windows && ignore" {
		t.Fatalf("edges = %+v", r.Edges)
	}
	if text := r.Edges[0].String(); !strings.HasSuffix(text, "dependency (only in builds with windows && ignore)") {
		t.Fatalf("text = %s", text)
	}
}

// A local replacement uses the original import path; it needs a go.mod
// but that manifest can declare a different module path.
func TestGoLocalReplacementManifest(t *testing.T) {
	files := map[string]string{
		"go.mod":        "module example.com/shop\n\ngo 1.22\n\nrequire example.com/lib v0.0.0\n\nreplace example.com/lib => ./lib\n",
		"main.go":       "package main\n\nimport \"example.com/lib/text\"\n\nvar _ = text.X\n",
		"lib/go.mod":    "module example.com/lib\n\ngo 1.22\n",
		"lib/text/t.go": "package text\n\nvar X = 1\n",
	}
	c := compiled(part("root", "*"), part("lib", "lib"))
	if r := exactReport(t, c, files); edgeList(r) != "main.go: root -> lib" || unknownList(r) != "" {
		t.Fatalf("matching replace: %s | %s", edgeList(r), unknownList(r))
	}
	files["lib/go.mod"] = "module example.com/moved\n\ngo 1.22\n"
	if r := exactReport(t, c, files); edgeList(r) != "main.go: root -> lib" || unknownList(r) != "" {
		t.Fatalf("mismatching replace: %s | %s", edgeList(r), unknownList(r))
	}
	// A replaced directory with no go.mod cannot supply the import.
	delete(files, "lib/go.mod")
	if r := exactReport(t, c, files); edgeList(r) != "" || unknownList(r) != "unresolved_import main.go example.com/lib/text go_module_mismatch" {
		t.Fatalf("replace to a directory with no go.mod: %s | %s", edgeList(r), unknownList(r))
	}
}

// Go modules name each other the way their own go.mod and the workspace
// say: replace directives in line and block form, with and without a
// version, and the directories a go.work uses.
func TestGoModulesResolveThroughReplaceAndWorkspace(t *testing.T) {
	files := map[string]string{
		"go.mod": "module example.com/shop // the root\n\ngo 1.22\n\nrequire (\n\texample.com/lib v0.0.0\n\texample.com/other v1.2.3\n\texample.com/quoted v0.0.0\n)\n\n" +
			"replace (\n\texample.com/lib => ./libs/lib // local\n\texample.com/other v1.2.3 => ./libs/other\n\texample.com/remote => example.com/fork v1.0.0\n)\n\n" +
			"replace \"example.com/quoted\" => \"./libs/quoted\"\n",
		"main.go": "package main\n\nimport (\n\t\"example.com/gen\"\n\t\"example.com/lib/text\"\n\t\"example.com/other\"\n\t\"example.com/quoted\"\n\t\"example.com/remote/x\"\n)\n\n" +
			"var _, _, _, _, _ = gen.G, text.X, other.O, quoted.Q, x.R\n",
		"libs/lib/go.mod":    "module example.com/lib\n",
		"libs/lib/text/t.go": "package text\n\nvar X = 1\n",
		"libs/other/go.mod":  "module example.com/other\n",
		"libs/other/o.go":    "package other\n\nvar O = 1\n",
		"libs/quoted/go.mod": "module \"example.com/quoted\"\n",
		"libs/quoted/q.go":   "package quoted\n\nvar Q = 1\n",
		// Two directories declare the same module: the workspace names
		// the one in use, whatever their order.
		"archive/gen/go.mod": "module example.com/gen\n",
		"archive/gen/g.go":   "package gen\n\nvar G = 0\n",
		"tools/gen/go.mod":   "module example.com/gen\n",
		"tools/gen/g.go":     "package gen\n\nvar G = 1\n",
		"go.work":            "go 1.22\n\nuse (\n\t.\n\t./tools/gen // the generator\n)\n",
	}
	c := compiled(part("root", "*"), part("lib", "libs/lib"), part("other", "libs/other"), part("quoted", "libs/quoted"), part("archive", "archive"), part("tools", "tools"))
	r := exactReport(t, c, files)
	if got, want := edgeList(r), "main.go: root -> lib; main.go: root -> other; main.go: root -> quoted; main.go: root -> tools"; got != want {
		t.Fatalf("edges:\n got %s\nwant %s", got, want)
	}
	if unknownList(r) != "" {
		t.Fatalf("unknown = %s", unknownList(r))
	}
	// Without the workspace neither directory is selected.
	delete(files, "go.work")
	if r := exactReport(t, c, files); strings.Contains(edgeList(r), "root -> archive") || strings.Contains(edgeList(r), "root -> tools") ||
		unknownList(r) != "unresolved_import main.go example.com/gen go_module_unselected" {
		t.Fatalf("with no go.work: %s | %s", edgeList(r), unknownList(r))
	}
	// A single-line use and a nested module's own replace.
	files["go.work"] = "use ./tools/gen\nuse .\n"
	files["tools/gen/go.mod"] = "module example.com/gen\n\nreplace example.com/lib => ../../libs/lib\n"
	files["tools/gen/g.go"] = "package gen\n\nimport \"example.com/lib/text\"\n\nvar G = text.X\n"
	if got := edgeList(exactReport(t, c, files)); !strings.Contains(got, "main.go: root -> tools") || !strings.Contains(got, "tools/gen/g.go: tools -> lib") {
		t.Fatalf("single-line use and a nested replace: %s", got)
	}
}

func TestGoWorkBareUsePaths(t *testing.T) {
	files := map[string]string{
		"go.work":       "go 1.22\nuse (\n  app\n  v2/lib\n)\n",
		"app/go.mod":    "module example.com/app\n",
		"app/main.go":   "package main\nimport _ \"example.com/lib\"\nfunc main() {}\n",
		"lib/go.mod":    "module example.com/lib\n",
		"lib/x.go":      "package lib\n",
		"v2/lib/go.mod": "module example.com/lib\n",
		"v2/lib/x.go":   "package lib\n",
	}
	c := compiled(part("app", "app"), part("lib-v1", "lib"), part("lib-v2", "v2/lib"))
	if r := exactReport(t, c, files); edgeList(r) != "app/main.go: app -> lib-v2" || unknownList(r) != "" {
		t.Fatalf("edges %q, unknowns %q", edgeList(r), unknownList(r))
	}
}

func TestGoWorkNearestWorkspace(t *testing.T) {
	files := map[string]string{
		"go.work":         "go 1.22\nuse ./a\n",
		"sub/go.work":     "go 1.22\nuse ./b\n",
		"a/go.mod":        "module example.com/lib\n",
		"a/x.go":          "package lib\n",
		"sub/b/go.mod":    "module example.com/lib\n",
		"sub/b/x.go":      "package lib\n",
		"sub/app/go.mod":  "module example.com/app\n",
		"sub/app/main.go": "package main\nimport _ \"example.com/lib\"\nfunc main() {}\n",
	}
	c := compiled(part("a", "a"), part("sub-b", "sub/b"), part("app", "sub/app"))
	t.Run("importer omitted", func(t *testing.T) {
		r := exactReport(t, c, files)
		const want = "unresolved_import sub/app/main.go example.com/lib go_module_unselected"
		if edgeList(r) != "" || unknownList(r) != want || r.Status != Partial {
			t.Fatalf("status %s, edges %q, unknowns %q", r.Status, edgeList(r), unknownList(r))
		}
	})
	t.Run("importer listed", func(t *testing.T) {
		files["go.work"] += "use ./sub/app\n"
		files["sub/go.work"] += "use ./app\n"
		if r := exactReport(t, c, files); edgeList(r) != "sub/app/main.go: app -> sub-b" || unknownList(r) != "" {
			t.Fatalf("edges %q, unknowns %q", edgeList(r), unknownList(r))
		}
	})
}

func TestGoModOneLineEmptyBlock(t *testing.T) {
	files := map[string]string{
		"go.mod":           "module example.com/app\nrequire ()\nreplace example.com/lib => ./local/lib\n",
		"main.go":          "package main\nimport _ \"example.com/lib\"\nfunc main() {}\n",
		"local/lib/go.mod": "module example.com/lib\n",
		"local/lib/x.go":   "package lib\n",
	}
	if r := exactReport(t, compiled(part("app", "*"), part("lib", "local/lib")), files); edgeList(r) != "main.go: app -> lib" || unknownList(r) != "" {
		t.Fatalf("edges %q, unknowns %q", edgeList(r), unknownList(r))
	}
}

func TestGoRemoteReplacementWithInTreeNamesake(t *testing.T) {
	for _, tc := range []struct{ name, require, replace string }{
		{"without a requirement", "", "example.com/lib"},
		{"with a requirement", "require example.com/lib v1.0.0\n", "example.com/lib"},
		{"with a versioned replacement", "require example.com/lib v1.0.0\n", "example.com/lib v1.0.0"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			files := map[string]string{
				"app/go.mod":  "module example.com/app\n" + tc.require + "replace " + tc.replace + " => github.com/upstream/lib v1.2.3\n",
				"app/main.go": "package main\nimport _ \"example.com/lib\"\nfunc main() {}\n",
				"lib/go.mod":  "module example.com/lib\n",
				"lib/x.go":    "package lib\n",
			}
			x, err := Extract(memoryTree(files), ExtractOptions{})
			if err != nil {
				t.Fatal(err)
			}
			got := x.Files["app/main.go"].Imports
			if len(got) != 1 || !got[0].External || got[0].Unknown != "" || got[0].Package != "" {
				t.Fatalf("imports = %+v, want one external import", got)
			}
		})
	}
}

func TestGoLocalReplacementMissingModuleDirective(t *testing.T) {
	files := map[string]string{
		"go.mod":        "module example.com/app\nreplace example.com/lib => ./badlib\n",
		"main.go":       "package main\nimport _ \"example.com/lib\"\nfunc main() {}\n",
		"badlib/go.mod": "",
		"badlib/x.go":   "package lib\n",
	}
	c := compiled(part("app", "*"), part("lib", "badlib"))
	t.Run("valid as a replacement, invalid as a main module", func(t *testing.T) {
		r := exactReport(t, c, files)
		const want = "no_go_module badlib/x.go  badlib/go.mod has no module directive"
		if edgeList(r) != "main.go: app -> lib" || unknownList(r) != want || r.UnknownCounts[KindNoGoModule] != 1 {
			t.Fatalf("edges %q, unknowns %q, counts %v", edgeList(r), unknownList(r), r.UnknownCounts)
		}
	})
	t.Run("invalid as a workspace main module", func(t *testing.T) {
		files["go.work"] = "go 1.26.11\nuse (\n.\n./badlib\n)\n"
		r := exactReport(t, c, files)
		const want = "no_go_module badlib/x.go  badlib/go.mod has no module directive; unresolved_import main.go example.com/lib go_module_unavailable"
		if edgeList(r) != "" || unknownList(r) != want || r.Status != Partial {
			t.Fatalf("status %s, edges %q, unknowns %q", r.Status, edgeList(r), unknownList(r))
		}
	})
}

func TestGoIgnoresPrefixedBasenames(t *testing.T) {
	for _, prefix := range []string{"_", "."} {
		t.Run(prefix, func(t *testing.T) {
			c := compiled(part("app", "app"), part("pkg", "pkg"))
			template := "pkg/" + prefix + "template.go"
			files := map[string]string{
				"go.mod":      "module example.com/app\n",
				"app/main.go": "package main\nfunc main() {}\n",
				"pkg/real.go": "package pkg\n",
				template:      "package {{.Pkg}}\n",
			}
			t.Run("unparseable file is noted", func(t *testing.T) {
				r := exactReport(t, c, files)
				if r.Status != Verified || len(r.Notes) != 1 || r.Notes[0].File != template || r.Languages["Go"].Files != 3 || r.Languages["Go"].Checked != 2 {
					t.Fatalf("status %s, notes %+v, Go %+v, unknowns %q", r.Status, r.Notes, r.Languages["Go"], unknownList(r))
				}
			})
			t.Run("valid imports are ignored", func(t *testing.T) {
				delete(files, template)
				ignored := "app/" + prefix + "ignored.go"
				files[ignored] = "package main\nimport _ \"example.com/app/pkg\"\n"
				r := exactReport(t, c, files)
				delete(files, ignored)
				if r.Status != Verified || edgeList(r) != "" || len(r.Notes) != 1 || r.Notes[0].File != ignored {
					t.Fatalf("status %s, notes %+v, edges %q", r.Status, r.Notes, edgeList(r))
				}
			})
			t.Run("ignored file cannot supply an import", func(t *testing.T) {
				files["pkg/empty/"+prefix+"ignored.go"] = "package empty\n"
				files["app/main.go"] = "package main\nimport _ \"example.com/app/pkg/empty\"\nfunc main() {}\n"
				r := exactReport(t, c, files)
				const want = "unresolved_import app/main.go example.com/app/pkg/empty missing_target"
				if r.Status != Partial || edgeList(r) != "" || unknownList(r) != want {
					t.Fatalf("status %s, edges %q, unknowns %q", r.Status, edgeList(r), unknownList(r))
				}
			})
		})
	}
}

// Go files under testdata and under directories that start with "_" or "."
// are in scope and read. One that does not parse is a note, because the go
// command never builds it; anywhere else it keeps the tree PARTIAL.
func TestGoFilesTheToolchainIgnores(t *testing.T) {
	files := map[string]string{
		"go.mod":                       "module example.com/shop\n",
		"internal/api/h.go":            "package api\n\nvar Y = 1\n",
		"internal/store/s.go":          "package store\n",
		"internal/store/testdata/t.go": "package broken\n\nimport (\n\t\"never closed\n",
		"internal/store/_drafts/d.go":  "package drafts\n\nimport \"example.com/shop/internal/api\"\n\nvar _ = api.Y\n",
		"internal/store/testdata/u.go": "package fixture\n\nimport \"example.com/shop/internal/api\"\n\nvar _ = api.Y\n",
	}
	c := compiled(uses("api", nil, "internal/api"), uses("store", []string{"api"}, "internal/store"))
	r := exactReport(t, c, files)
	if r.Status != Verified || len(r.Unknown) != 0 || len(r.Edges) != 0 {
		t.Fatalf("status = %s, unknown = %s, edges = %s", r.Status, unknownList(r), edgeList(r))
	}
	if len(r.Notes) != 1 || r.Notes[0].File != "internal/store/testdata/t.go" || r.Notes[0].Reason != "ignored by the Go toolchain, not parsed" {
		t.Fatalf("notes = %+v", r.Notes)
	}
	// The files that do parse there are read: without the dependency their
	// uses are named.
	undeclared := compiled(part("api", "internal/api"), part("store", "internal/store"))
	if got, want := edgeList(exactReport(t, undeclared, files)), "internal/store/_drafts/d.go: store -> api; internal/store/testdata/u.go: store -> api"; got != want {
		t.Fatalf("edges:\n got %s\nwant %s", got, want)
	}
	files["internal/store/broken.go"] = "package store\n\nimport (\n\t\"never closed\n"
	if r := exactReport(t, c, files); r.Status != Partial || unknownList(r) != "unparsed internal/store/broken.go  the Go import section does not parse" {
		t.Fatalf("a broken file the toolchain builds: %s %s", r.Status, unknownList(r))
	}
}

// A whole tree is read with each entry's mode: a symbolic link to a file of
// the tree is read through, a link that leaves the tree or names nothing is
// unread with the reason, and so is a submodule.
func TestWholeTreeReadsLinksAndSubmodulesByMode(t *testing.T) {
	texts := map[string]string{
		"go.mod":                "module example.com/shop\n",
		"internal/api/h.go":     "package api\n\nvar Y = 1\n",
		"internal/store/s.go":   "package store\n\nimport \"example.com/shop/internal/api\"\n\nvar _ = api.Y\n",
		"internal/web/link.go":  "../store/s.go",
		"internal/web/out.go":   "../../../elsewhere/x.go",
		"internal/web/abs.go":   "/etc/x.go",
		"internal/web/gone.go":  "missing.go",
		"internal/web/chain.go": "link.go",
	}
	tree := memoryTree(texts)
	tree.Files = nil
	for f := range texts {
		mode := "100644"
		if strings.HasPrefix(f, "internal/web/") {
			mode = "120000"
		}
		tree.Entries = append(tree.Entries, TreeEntry{Path: f, Mode: mode, Blob: "b-" + f})
	}
	tree.Entries = append(tree.Entries, TreeEntry{Path: "internal/web/sub.go", Mode: "160000", Blob: "c0"})
	r, err := CheckTree(compiled(part("api", "internal/api"), uses("store", []string{"api"}, "internal/store"), part("web", "internal/web")), tree)
	if err != nil {
		t.Fatal(err)
	}
	if got, want := edgeList(r), "internal/web/link.go: web -> api"; got != want {
		t.Fatalf("edges:\n got %s\nwant %s", got, want)
	}
	link := "a symbolic link whose target is not a file of this tree"
	want := "unread internal/web/abs.go  " + link + "; unread internal/web/chain.go  " + link + "; unread internal/web/gone.go  " + link + "; unread internal/web/out.go  " + link + "; unread internal/web/sub.go  submodule"
	if got := unknownList(r); got != want {
		t.Fatalf("unknown:\n got %s\nwant %s", got, want)
	}
	if r.Status != Drifted {
		t.Fatalf("status = %s", r.Status)
	}
}

// The imported names of a large file are not read (that parses the whole
// file); the use itself is.
func TestLargeGoFileKeepsItsUsesWithoutNames(t *testing.T) {
	big := "package main\n\nimport \"example.com/shop/store\"\n\nvar _ = store.Open\n// " + strings.Repeat("x", namesByteLimit) + "\n"
	files := map[string]string{
		"go.mod":         "module example.com/shop\n\ngo 1.22\n",
		"main.go":        big,
		"small/main.go":  "package main\n\nimport \"example.com/shop/store\"\n\nvar _ = store.Open\n",
		"store/store.go": "package store\n\nfunc Open() {}\n",
	}
	x, err := Extract(memoryTree(files), ExtractOptions{Names: true})
	if err != nil {
		t.Fatal(err)
	}
	if sites := x.Files["main.go"].Imports; len(sites) != 1 || sites[0].Package != "store" || len(sites[0].Names) != 0 {
		t.Fatalf("large file sites = %+v", sites)
	}
	if sites := x.Files["small/main.go"].Imports; len(sites) != 1 || len(sites[0].Names) != 1 || sites[0].Names[0] != "Open" {
		t.Fatalf("small file sites = %+v", sites)
	}
}

func TestGoReviewConnectionNames(t *testing.T) {
	files := map[string]string{
		"go.mod":         "module example.org/app\n",
		"main.go":        "package main\nimport \"example.org/app/cache\"\nfunc main() { cache.Real(); cache := struct{ Ghost func() }{}; cache.Ghost() }\n",
		"cache/cache.go": "package cache\nfunc Real() {}\n",
	}
	c := skeletonOf(t, files, SkeletonOptions{}).Contract
	if len(c.Connections) != 1 || !strings.Contains(c.Connections[0].Carries, "Real") || strings.Contains(c.Connections[0].Carries, "Ghost") {
		t.Fatalf("connections %+v", c.Connections)
	}
}

func TestGoConnectionNamesUseTheDeclaredPackageName(t *testing.T) {
	files := map[string]string{
		"go.mod":         "module example.org/app\n",
		"main.go":        "package main\nimport \"example.org/app/cache\"\nfunc main() { disk.Real(); cache.Ghost() }\n",
		"globals.go":     "package main\nvar cache struct{ Ghost func() }\n",
		"cache/cache.go": "package disk\nfunc Real() {}\n",
	}
	c := skeletonOf(t, files, SkeletonOptions{}).Contract
	if len(c.Connections) != 1 || c.Connections[0].Carries != "Real" {
		t.Fatalf("connections %+v", c.Connections)
	}
}

func TestGoReviewBuildHeader(t *testing.T) {
	for _, tc := range []struct{ name, header, constraint string }{
		{name: "BOM", header: "\ufeff//go:build windows\n", constraint: "windows"},
		{name: "duplicate", header: "//go:build linux\n//go:build windows\n"},
		{name: "malformed", header: "//go:build linux &&\n"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			files := map[string]string{
				"go.mod":     "module example.org/app\n",
				"main.go":    tc.header + "\npackage main\nimport _ \"example.org/app/lib\"\nfunc main() {}\n",
				"lib/lib.go": "package lib\n",
			}
			r := exactReport(t, compiled(part("app", "*"), part("lib", "lib")), files)
			if tc.constraint != "" {
				if len(r.Edges) != 1 || r.Edges[0].Constraint != tc.constraint || len(r.Unknown) != 0 {
					t.Fatalf("edges %+v, unknowns %q", r.Edges, unknownList(r))
				}
			} else if r.Status != Partial || len(r.Edges) != 0 || len(r.Unknown) != 1 || r.Unknown[0].Kind != KindUnparsed {
				t.Fatalf("status %s, edges %q, unknowns %q", r.Status, edgeList(r), unknownList(r))
			}
		})
	}
}

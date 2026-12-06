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
		// Two //go:build lines are refused by the go command.
		{"store/open.go", "//go:build linux\n//go:build cgo\n\npackage store\n", ""},
		// //go:build decides alone when both forms are present.
		{"store/open.go", "//go:build linux || darwin\n// +build linux darwin\n\npackage store\n", "linux || darwin"},
		{"store/open.go", "// +build linux,cgo !windows\n\npackage store\n", "(linux && cgo) || !windows"},
	} {
		if got := goConstraint(c.file, c.text); got != c.want {
			t.Errorf("%s %q: constraint = %q, want %q", c.file, c.text, got, c.want)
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

// A replace directive that points at a directory whose go.mod declares
// another module path is a build the go command refuses: the import is
// undecided and charged to nobody.
func TestGoReplaceToAnotherModuleIsUndecided(t *testing.T) {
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
	r := exactReport(t, c, files)
	if edgeList(r) != "" || unknownList(r) != "unresolved_import main.go example.com/lib/text go_module_mismatch" {
		t.Fatalf("mismatching replace: %s | %s", edgeList(r), unknownList(r))
	}
	if text := r.Unknown[0].String(); !strings.Contains(text, "a replace directive points it at a directory with no go.mod that declares that module") {
		t.Fatalf("text = %s", text)
	}
	// The same holds for a replaced directory with no go.mod at all.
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
		"go.mod": "module example.com/shop // the root\n\ngo 1.22\n\nrequire (\n\texample.com/lib v0.0.0\n\texample.com/other v1.2.3\n)\n\n" +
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
	// Without the workspace the shallowest, then first, directory supplies
	// the module.
	delete(files, "go.work")
	if got := edgeList(exactReport(t, c, files)); !strings.Contains(got, "main.go: root -> archive") || strings.Contains(got, "root -> tools") {
		t.Fatalf("with no go.work: %s", got)
	}
	// A single-line use and a nested module's own replace.
	files["go.work"] = "use ./tools/gen\nuse .\n"
	files["tools/gen/go.mod"] = "module example.com/gen\n\nreplace example.com/lib => ../../libs/lib\n"
	files["tools/gen/g.go"] = "package gen\n\nimport \"example.com/lib/text\"\n\nvar G = text.X\n"
	if got := edgeList(exactReport(t, c, files)); !strings.Contains(got, "main.go: root -> tools") || !strings.Contains(got, "tools/gen/g.go: tools -> lib") {
		t.Fatalf("single-line use and a nested replace: %s", got)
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

// Files are read together a bounded number of bytes at a time where the
// tree gives their sizes, so large files are never all in memory.
func TestReadsAreBoundedByBytes(t *testing.T) {
	tree := Tree{}
	var paths []string
	for _, e := range []TreeEntry{{Path: "a.go", Size: 40 << 20}, {Path: "b.go", Size: 30 << 20}, {Path: "c.go", Size: 30 << 20}, {Path: "d.go", Size: 70 << 20}, {Path: "e.go"}, {Path: "f.go", Size: 1}} {
		tree.Entries = append(tree.Entries, e)
		tree.Files = append(tree.Files, e.Path)
		paths = append(paths, e.Path)
	}
	s, err := NewSnapshot(tree)
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, chunk := range s.chunks(paths) {
		got = append(got, strings.Join(chunk, "+"))
	}
	if want := "a.go | b.go+c.go | d.go | e.go+f.go"; strings.Join(got, " | ") != want {
		t.Fatalf("chunks = %s, want %s", strings.Join(got, " | "), want)
	}
	// With no sizes a read is bounded by the number of files alone.
	var many []string
	for i := 0; i < ReadChunk+3; i++ {
		many = append(many, "x.go")
	}
	if chunks := (&Snapshot{}).chunks(many); len(chunks) != 2 || len(chunks[0]) != ReadChunk || len(chunks[1]) != 3 {
		t.Fatalf("unsized chunks = %d", len(chunks))
	}
	if chunks := s.chunks(nil); len(chunks) != 0 {
		t.Fatalf("no paths gave %d chunks", len(chunks))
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

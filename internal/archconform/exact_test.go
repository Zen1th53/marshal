package archconform

import (
	"fmt"
	"sort"
	"strings"
	"testing"

	"github.com/Zen1th53/marshal/internal/projectcontext"
)

// compiled is a contract held to the exact rules.
func compiled(parts ...projectcontext.Component) projectcontext.Contract {
	return projectcontext.Contract{ID: "shop", Revision: 3, ExplicitDependencies: true, Compiled: &projectcontext.Compiled{Engine: EngineVersion}, Components: parts}
}

func part(id string, paths ...string) projectcontext.Component {
	return projectcontext.Component{ID: id, Paths: paths}
}

func uses(id string, deps []string, paths ...string) projectcontext.Component {
	return projectcontext.Component{ID: id, Paths: paths, Dependencies: deps}
}

func exactReport(t *testing.T, c projectcontext.Contract, files map[string]string) Report {
	t.Helper()
	r, err := CheckTree(c, memoryTree(files))
	if err != nil {
		t.Fatal(err)
	}
	return r
}

func edgeList(r Report) string {
	var out []string
	for _, f := range r.Edges {
		out = append(out, f.File+": "+f.Part+" -> "+f.Uses)
	}
	sort.Strings(out)
	return strings.Join(out, "; ")
}

func unknownList(r Report) string {
	var out []string
	for _, f := range r.Unknown {
		out = append(out, strings.TrimSpace(f.Kind+" "+f.File+" "+f.Import+" "+f.Reason))
	}
	sort.Strings(out)
	return strings.Join(out, "; ")
}

func TestExactCheckRejectsDirectoryUnderDirectFilesSelector(t *testing.T) {
	for _, dir := range []string{"internal", "internal.v2"} {
		t.Run(dir, func(t *testing.T) {
			api := part("api", dir)
			api.Parent = "root"
			c := compiled(part("root", "*"), api)
			report := exactReport(t, c, map[string]string{
				"go.mod":            "module example.com/app\n",
				"main.go":           "package main\nimport _ \"example.com/app/" + dir + "/srv\"\nfunc main() {}\n",
				dir + "/srv/srv.go": "package srv\n",
			})
			if report.Status != Drifted || len(report.Findings) == 0 || !strings.Contains(report.Findings[0].Reason, "not inside any path") {
				t.Fatalf("directory under a file selector: %s %v", report.Status, report.Findings)
			}
		})
	}
}

// A path named by two active parts is a tie, a child repeating its parent's
// path included. Both parts and the path are named; a removed part ties
// with nothing.
func TestTiesNameBothPartsAndThePath(t *testing.T) {
	gone := part("old", "web")
	gone.Removed = true
	child := part("login", "web")
	child.Parent = "site"
	c := compiled(part("site", "web"), child, part("api", "internal/api", "lib/*"), part("util", "lib/*"), gone)
	ties := NewMap(c).Ties()
	if len(ties) != 2 {
		t.Fatalf("ties = %v", ties)
	}
	got := ties[0].String() + " | " + ties[1].String()
	want := `path "lib/*" is listed by two parts, "api" and "util" | path "web" is listed by two parts, "site" and "login"`
	if got != want {
		t.Fatalf("ties:\n got %s\nwant %s", got, want)
	}
	snap, err := NewSnapshot(memoryTree(map[string]string{"web/a.ts": "", "lib/x.py": "", "internal/api/a.go": "package api\n"}))
	if err != nil {
		t.Fatal(err)
	}
	problems := strings.Join(Admit(c, snap).Problems(), "\n")
	for _, want := range []string{`"site" and "login"`, `"api" and "util"`, `path "web"`, "exactly one"} {
		if !strings.Contains(problems, want) {
			t.Errorf("refusal lacks %q:\n%s", want, problems)
		}
	}
	// The same directory and its direct-files selector are two different
	// things: one part may hold the files, another the directories below.
	if ties := NewMap(compiled(part("files", "lib/*"), part("tree", "lib"))).Ties(); len(ties) != 0 {
		t.Fatalf("a directory and its selector tied: %v", ties)
	}
}

// The most specific match owns a file: the file's own path, then the
// selector of its directory, then its directories from the nearest up.
// "*" owns the repository root's own files and nothing below them.
func TestSelectorsOwnDirectFilesOnly(t *testing.T) {
	m := NewMap(compiled(part("root", "*"), part("pkg", "pkg"), part("pkgfiles", "pkg/*"), part("special", "pkg/special.go"), part("deep", "pkg/a/b")))
	for file, want := range map[string]string{
		"main.go":         "root",
		"Makefile":        "root",
		"pkg/x.go":        "pkgfiles",
		"pkg/special.go":  "special",
		"pkg/a/y.go":      "pkg",
		"pkg/a/b/z.go":    "deep",
		"pkg/a/b/c/w.go":  "deep",
		"other/file.go":   "",
		"other/sub/f.go":  "",
		"pkg/special.goo": "pkgfiles",
	} {
		if got := m.Owner(file); got != want {
			t.Errorf("Owner(%q) = %q, want %q", file, got, want)
		}
	}
	// "." stays refused as a path: the root is named by "*" or by files.
	if projectcontext.ValidPath(".") {
		t.Fatal(`"." became a valid component path`)
	}
	if dir, ok := projectcontext.DirectFiles("*"); !ok || dir != "." {
		t.Fatalf(`DirectFiles("*") = %q, %v`, dir, ok)
	}
}

// A Go import names a package directory and is charged to the owners of the
// Go files directly in it. The repository root's own package works the same
// way, so a project whose library lives in its root is no longer verified
// by omission.
func TestGoImportIsChargedToTheOwnersOfThePackageFiles(t *testing.T) {
	files := map[string]string{
		"go.mod":            "module example.com/tool\n\ngo 1.22\n",
		"tool.go":           "package tool\n",
		"tool_test.go":      "package tool\n",
		"args.go":           "package tool\n",
		"doc/gen.go":        "package doc\n\nimport \"example.com/tool\"\n\nvar _ = tool.X\n",
		"cmd/tool/main.go":  "package main\n\nimport (\n\t\"example.com/tool\"\n\t\"example.com/tool/doc\"\n)\n\nvar _, _ = tool.X, doc.Y\n",
		"internal/x/x.go":   "package x\n",
		"internal/x/y.go":   "package x\n",
		"internal/use/u.go": "package use\n\nimport \"example.com/tool/internal/x\"\n\nvar _ = x.Z\n",
	}
	c := compiled(part("root", "*"), part("doc", "doc"), part("cmd", "cmd"), part("x", "internal/x"), part("use", "internal/use"))
	r := exactReport(t, c, files)
	if got, want := edgeList(r), "cmd/tool/main.go: cmd -> doc; cmd/tool/main.go: cmd -> root; doc/gen.go: doc -> root; internal/use/u.go: use -> x"; got != want {
		t.Fatalf("edges:\n got %s\nwant %s", got, want)
	}
	if r.Status != Drifted {
		t.Fatalf("status = %s", r.Status)
	}
	// A package split between two parts file by file is charged to both.
	split := compiled(part("root", "*"), part("doc", "doc"), part("cmd", "cmd"), part("xa", "internal/x/x.go"), part("xb", "internal/x/y.go"), part("use", "internal/use"))
	if got := edgeList(exactReport(t, split, files)); !strings.Contains(got, "internal/use/u.go: use -> xa") || !strings.Contains(got, "internal/use/u.go: use -> xb") {
		t.Fatalf("a split package was not charged to both owners: %s", got)
	}
	// A package that has only test files is charged to their owner.
	files["only/only_test.go"] = "package only\n"
	files["internal/use/t.go"] = "package use\n\nimport \"example.com/tool/only\"\n\nvar _ = only.T\n"
	tests := compiled(part("root", "*"), part("doc", "doc"), part("cmd", "cmd"), part("x", "internal/x"), part("use", "internal/use"), part("only", "only"))
	if got := edgeList(exactReport(t, tests, files)); !strings.Contains(got, "internal/use/t.go: use -> only") {
		t.Fatalf("a test-only package was not charged: %s", got)
	}
}

// An import whose target is not in the tree is an undecided site with the
// reason missing_target. It is never charged to the part above it.
func TestMissingTargetIsNeverChargedToAnAncestor(t *testing.T) {
	files := map[string]string{
		"go.mod":              "module example.com/shop\n\ngo 1.22\n",
		"internal/api/h.go":   "package api\n\nimport \"example.com/shop/internal/store/generated\"\n\nvar _ = generated.X\n",
		"internal/store/s.go": "package store\n",
		"web/app.ts":          "import { gone } from './lib/missing';\nimport { there } from './lib/there';\n",
		"web/lib/there.ts":    "export const there = 1;\n",
		"svc/main.py":         "from svc.models import user\nimport svc.absent.thing\n",
		"svc/__init__.py":     "",
		"svc/models/user.py":  "",
	}
	c := compiled(part("api", "internal/api"), part("store", "internal/store"), part("web", "web/*"), part("weblib", "web/lib"), part("svc", "svc/*"), part("models", "svc/models"))
	r := exactReport(t, c, files)
	if got, want := edgeList(r), "svc/main.py: svc -> models; web/app.ts: web -> weblib"; got != want {
		t.Fatalf("edges:\n got %s\nwant %s", got, want)
	}
	want := "unresolved_import internal/api/h.go example.com/shop/internal/store/generated missing_target; unresolved_import svc/main.py svc.absent.thing missing_target; unresolved_import web/app.ts ./lib/missing missing_target"
	if got := unknownList(r); got != want {
		t.Fatalf("unknown:\n got %s\nwant %s", got, want)
	}
	for _, f := range r.Unknown {
		if f.Line == 0 || !strings.Contains(f.String(), "no file is there") {
			t.Errorf("an undecided site without its line or reason: %+v (%s)", f, f)
		}
	}
	// The same tree under the legacy rules charges the missing Go package
	// to the part above it: that is the behaviour legacy contracts keep.
	legacy := c
	legacy.Compiled = nil
	old := exactReport(t, legacy, files)
	if !old.Legacy || !strings.Contains(edgeList(old), "internal/api/h.go: api -> store") {
		t.Fatalf("legacy check changed: legacy=%v edges=%s", old.Legacy, edgeList(old))
	}
}

// A file is tried before a directory of the same stem, and a compiled
// output name finds its TypeScript source.
func TestSameStemResolvesToTheFile(t *testing.T) {
	files := map[string]string{
		"src/app.ts":             "import { a } from './telemetry';\nimport { b } from './telemetry/index';\nimport { c } from './server.js';\nimport d from './widgets';\n",
		"src/telemetry.ts":       "export const a = 1;\n",
		"src/telemetry/index.ts": "export const b = 1;\n",
		"src/server.ts":          "export const c = 1;\n",
		"src/widgets/index.tsx":  "export default 1;\n",
	}
	c := compiled(part("app", "src/app.ts"), part("tele-file", "src/telemetry.ts"), part("tele-dir", "src/telemetry"), part("server", "src/server.ts"), part("widgets", "src/widgets"))
	r := exactReport(t, c, files)
	if got, want := edgeList(r), "src/app.ts: app -> server; src/app.ts: app -> tele-dir; src/app.ts: app -> tele-file; src/app.ts: app -> widgets"; got != want {
		t.Fatalf("edges:\n got %s\nwant %s", got, want)
	}
	if len(r.Unknown) != 0 {
		t.Fatalf("unknown = %s", unknownList(r))
	}
}

// Scope leaves a file out only on evidence, and names the rule.
func TestScopeByEvidence(t *testing.T) {
	files := []string{
		"main.go", "build/gen.go", "dist/app.js", "third_party/lib/x.go", "pkg/testdata/t.go", ".github/scripts/x.py", "_tools/t.go",
		"vendor/modules.txt", "vendor/example.com/dep/d.go", "web/vendor/jq.js", "sub/vendor/modules.txt", "sub/vendor/a/a.go",
		"web/node_modules/m/i.js", "svc/__pycache__/x.py", ".marshal/state.go", "pkg/.marshal/kept.go", ".git/hooks/h.py",
	}
	scope := NewScope(files)
	in := map[string]bool{"main.go": true, "build/gen.go": true, "dist/app.js": true, "third_party/lib/x.go": true, "pkg/testdata/t.go": true,
		".github/scripts/x.py": true, "_tools/t.go": true, "web/vendor/jq.js": true, "pkg/.marshal/kept.go": true}
	for _, f := range files {
		if got := scope.InScope(f); got != in[f] {
			t.Errorf("InScope(%q) = %v, want %v (rule %q)", f, got, in[f], scope.Excluded(f))
		}
	}
	for file, rule := range map[string]string{
		"vendor/example.com/dep/d.go": "a Go vendor tree (vendor/modules.txt)",
		"sub/vendor/a/a.go":           "a Go vendor tree (sub/vendor/modules.txt)",
		"web/node_modules/m/i.js":     "node_modules (installed packages)",
		"svc/__pycache__/x.py":        "__pycache__ (Python bytecode)",
		".marshal/state.go":           "Marshal's state folder",
		".git/hooks/h.py":             "Git's own folder",
	} {
		if got := scope.Excluded(file); got != rule {
			t.Errorf("Excluded(%q) = %q, want %q", file, got, rule)
		}
	}
	// The legacy scope is the list legacy contracts were accepted under.
	legacy := LegacyScope()
	for _, f := range []string{"build/gen.go", "dist/app.js", "third_party/lib/x.go", "pkg/testdata/t.go", ".github/scripts/x.py", "web/vendor/jq.js"} {
		if legacy.InScope(f) || InScope(f) {
			t.Errorf("the legacy scope holds %q", f)
		}
	}
	if !legacy.InScope("main.go") || !legacy.InScope("_tools/t.go") {
		t.Fatal("the legacy scope lost ordinary source")
	}
	// A scope that probes the tree gives the same answers as one built from
	// the file list.
	set := map[string]bool{}
	for _, f := range files {
		set[f] = true
	}
	probe := ProbeScope(func(p string) bool { return set[p] })
	for _, f := range files {
		if probe.InScope(f) != scope.InScope(f) {
			t.Errorf("probe scope disagrees on %q", f)
		}
	}
	if !probe.SkipsDir("vendor") || probe.SkipsDir("web/vendor") || !probe.SkipsDir("web/node_modules") || probe.SkipsDir("pkg/testdata") {
		t.Fatal("SkipsDir disagrees with the scope")
	}
}

// A contract without the compiled mark is checked exactly as before and
// says so; the same contract with the mark is held to the exact rules.
func TestLegacyContractKeepsItsRules(t *testing.T) {
	files := map[string]string{
		"go.mod":                 "module example.com/shop\n\ngo 1.22\n",
		"internal/api/h.go":      "package api\n",
		"internal/api/gen/g.go":  "package gen\n",
		"internal/store/s.go":    "package store\n",
		"internal/testdata/t.go": "package broken\nfunc (\n",
		".tools/x.go":            "package tools\n",
	}
	c := projectcontext.Contract{ID: "shop", Revision: 1, ExplicitDependencies: true, Components: []projectcontext.Component{
		part("api", "internal/api"), part("store", "internal/store"), part("dup", "internal/api"),
	}}
	// Under the released legacy rules both parts own internal/api.
	// Fixtures are out of scope and skipped dot-directory source is reported.
	legacy := exactReport(t, c, files)
	if !legacy.Legacy || legacy.Status != Partial || legacy.InScope != 3 || len(legacy.Findings) != 0 ||
		len(legacy.UnimplementedParts) != 0 || legacy.UnknownCounts[KindSkippedSource] != 1 {
		t.Fatalf("legacy report = %+v", legacy)
	}
	c.Compiled = &projectcontext.Compiled{Engine: EngineVersion}
	exact := exactReport(t, c, files)
	if exact.Legacy || exact.InScope != 5 || exact.Status != Drifted {
		t.Fatalf("exact report = %+v", exact)
	}
	var unowned []string
	for _, f := range exact.Findings {
		if f.Kind == KindUnowned {
			unowned = append(unowned, f.File)
		}
	}
	if got := strings.Join(unowned, ","); got != ".tools/x.go,internal/testdata/t.go" {
		t.Fatalf("unowned = %s", got)
	}
}

// A declared path that matches no file is reported and keeps the tree from
// VERIFIED; a part with no file at all is one "unimplemented" entry.
func TestDeclaredPathThatMatchesNoFile(t *testing.T) {
	files := map[string]string{"go.mod": "module example.com/shop\n", "internal/api/h.go": "package api\n"}
	c := compiled(part("api", "internal/api", "internal/apy", "internal/gone/*"), part("planned", "internal/next"))
	r := exactReport(t, c, files)
	if r.Status != Partial || len(r.Findings) != 0 {
		t.Fatalf("report = %+v", r)
	}
	want := "missing_path internal/apy; missing_path internal/gone/*; unimplemented"
	if got := unknownList(r); got != want {
		t.Fatalf("unknown:\n got %s\nwant %s", got, want)
	}
	for _, f := range r.Unknown {
		if f.Kind == KindMissingPath && !strings.Contains(f.String(), "matches no file") {
			t.Fatalf("text = %s", f)
		}
	}
	snap, err := NewSnapshot(memoryTree(files))
	if err != nil {
		t.Fatal(err)
	}
	a := Admit(c, snap)
	if len(a.Problems()) != 0 || strings.Join(a.MissingPaths, ",") != "api: internal/apy,api: internal/gone/*,planned: internal/next" {
		t.Fatalf("admission = %+v", a)
	}
}

// What submit admits, the check never reads as an ownership failure: both
// call the same ownership and scope functions on the same snapshot.
func TestAdmittedContractHasNoOwnershipFailure(t *testing.T) {
	files := map[string]string{
		"go.mod": "module example.com/shop\n", "main.go": "package main\n", "internal/api/h.go": "package api\n",
		"build/gen.go": "package gen\n", ".ci/x.py": "", "pkg/testdata/t.go": "package t\n", "vendor/modules.txt": "", "vendor/a/a.go": "package a\n",
	}
	tree := memoryTree(files)
	snap, err := NewSnapshot(tree)
	if err != nil {
		t.Fatal(err)
	}
	short := compiled(part("root", "main.go"), part("api", "internal"))
	a := Admit(short, snap)
	if got := strings.Join(a.Unowned, ","); got != ".ci/x.py,build/gen.go,pkg/testdata/t.go" {
		t.Fatalf("unowned = %s", got)
	}
	if text := strings.Join(a.Problems(), "\n"); !strings.Contains(text, "3 source file(s) belong to no part") || !strings.Contains(text, "add component paths covering .ci, build, pkg/testdata") {
		t.Fatalf("refusal = %s", text)
	}
	full := compiled(part("root", "*"), part("api", "internal"), part("build", "build"), part("ci", ".ci"), part("pkg", "pkg"))
	if problems := Admit(full, snap).Problems(); len(problems) != 0 {
		t.Fatalf("a covering contract was refused: %v", problems)
	}
	r, err := CheckTree(full, tree)
	if err != nil {
		t.Fatal(err)
	}
	for _, f := range r.Findings {
		if f.Kind == KindUnowned {
			t.Fatalf("admitted contract has an unowned file: %s", f)
		}
	}
	if r.Status != Verified {
		t.Fatalf("status = %s: %v %v", r.Status, r.Findings, r.Unknown)
	}
}

// The gates check a handful of files against one snapshot: a deleted file
// is held to ownership only, a symbolic link is read through, and a
// submodule is unread, never a file with no imports.
func TestCheckChangedReadsThroughTheSnapshot(t *testing.T) {
	texts := map[string]string{
		"go.mod":              "module example.com/shop\n",
		"internal/api/h.go":   "package api\n\nimport \"example.com/shop/internal/store\"\n\nvar _ = store.X\n",
		"internal/api/l.go":   "../store/s.go",
		"internal/store/s.go": "package store\n\nimport \"example.com/shop/internal/api\"\n\nvar _ = api.Y\n",
		"docs/x.md":           "text",
	}
	tree := memoryTree(texts)
	tree.Files = nil
	for f := range texts {
		mode := "100644"
		if f == "internal/api/l.go" {
			mode = "120000"
		}
		tree.Entries = append(tree.Entries, TreeEntry{Path: f, Mode: mode, Blob: "b-" + f})
	}
	tree.Entries = append(tree.Entries, TreeEntry{Path: "internal/store/sub.go", Mode: "160000", Blob: "c0"})
	snap, err := NewSnapshot(tree)
	if err != nil {
		t.Fatal(err)
	}
	m := NewMap(compiled(part("api", "internal/api"), part("store", "internal/store")))
	findings, unknowns, err := CheckChanged(m, snap, []string{"internal/api/h.go", "internal/api/l.go", "internal/api/deleted.go", "internal/store/sub.go", "docs/x.md", "internal/api/h.go"}, []string{"api"})
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, f := range findings {
		got = append(got, fmt.Sprintf("%s %s %s>%s", f.Kind, f.File, f.Part, f.Uses))
	}
	want := "unowned docs/x.md >; undeclared_dependency internal/api/h.go api>store; outside_task internal/store/sub.go store>"
	if strings.Join(got, "; ") != want {
		t.Fatalf("findings:\n got %s\nwant %s", strings.Join(got, "; "), want)
	}
	if len(unknowns) != 1 || unknowns[0].Kind != KindUnread || unknowns[0].File != "internal/store/sub.go" || unknowns[0].Reason != "submodule" {
		t.Fatalf("unknowns = %+v", unknowns)
	}
	owned := m.OwnedFiles(snap, []string{"api", "store", "nobody"})
	if !owned["api"] || !owned["store"] || owned["nobody"] {
		t.Fatalf("owned = %v", owned)
	}
}

// The digest names the tree: the same entries in any order give the same
// digest, and a changed mode or object gives another.
func TestSnapshotDigest(t *testing.T) {
	entries := []TreeEntry{{Path: "b.go", Mode: "100644", Blob: "2"}, {Path: "a.go", Mode: "100644", Blob: "1"}, {Path: ".marshal/x", Mode: "100644", Blob: "9"}}
	digest := func(e []TreeEntry) string {
		s, err := NewSnapshot(Tree{Entries: e})
		if err != nil {
			t.Fatal(err)
		}
		return s.Digest()
	}
	first := digest(entries)
	if !strings.HasPrefix(first, "sha256:") || first != digest([]TreeEntry{entries[1], entries[0]}) {
		t.Fatalf("digest depends on order or on Marshal's own folder: %s", first)
	}
	changed := []TreeEntry{{Path: "b.go", Mode: "100755", Blob: "2"}, entries[1]}
	if digest(changed) == first {
		t.Fatal("a changed mode kept the digest")
	}
}

func TestCompiledJSMaskingCountsHiddenImport(t *testing.T) {
	r := exactReport(t, compiled(part("a", "a"), part("b", "b")), map[string]string{
		"a/x.js": "const of = 4; z = of / 2; require('../b/b'); y = 1 / 3\n",
		"b/b.js": "export const b = 1\n",
	})
	if edgeList(r) != "a/x.js: a -> b" && (r.Status != Partial || !strings.Contains(unknownList(r), "../b/b")) {
		t.Fatalf("masked import was lost: %s edges=%+v unknown=%+v", r.Status, r.Edges, r.Unknown)
	}
}

func TestCompiledReportCountsVendorExclusion(t *testing.T) {
	r := exactReport(t, compiled(part("root", "*"), part("vendor", "vendor")), map[string]string{
		"go.mod":             "module example.org/app\n",
		"main.go":            "package main\n",
		"vendor/modules.txt": "# example.org/lib v1.0.0\n",
		"vendor/lib/v.go":    "package lib\n",
	})
	if r.SkippedSource != 1 || len(r.SkippedSourceSample) != 1 || r.SkippedSourceSample[0] != "vendor/lib/v.go" ||
		len(r.Notes)+len(r.Unknown) == 0 || !strings.Contains(fmt.Sprint(r.Notes, r.Unknown), "vendor/modules.txt") {
		t.Fatalf("vendor source exclusion absent: %d %v notes=%v unknown=%v", r.SkippedSource, r.SkippedSourceSample, r.Notes, r.Unknown)
	}
}

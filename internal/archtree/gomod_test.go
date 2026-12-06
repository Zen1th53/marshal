package archtree

import (
	"context"
	"strings"
	"testing"

	"github.com/Zen1th53/marshal/internal/archconform"
	"github.com/Zen1th53/marshal/internal/projectcontext"
)

func TestOversizedWorkspaceManifestKeepsImportUndecided(t *testing.T) {
	root := t.TempDir()
	git(t, root, "init", "-q")
	write(t, root, "go.mod", "module example.org/app\n\ngo 1.26\n")
	write(t, root, "go.work", "go 1.26\n\nuse (\n.\n./lib\n)\n")
	write(t, root, "main.go", "package main\nimport _ \"example.org/dep\"\nfunc main() {}\n")
	write(t, root, "lib/go.mod", "module example.org/dep\n\ngo 1.26\n\n// "+strings.Repeat("x", ByteLimit)+"\n")
	write(t, root, "lib/lib.go", "package dep\n")
	git(t, root, "add", "-A")
	git(t, root, "commit", "-q", "-m", "fixture")
	tree, err := Commit(context.Background(), root, "HEAD")
	if err != nil {
		t.Fatal(err)
	}
	x, err := archconform.Extract(tree, archconform.ExtractOptions{})
	if err != nil {
		t.Fatal(err)
	}
	c := projectcontext.Contract{ID: "app", ExplicitDependencies: true, Compiled: &projectcontext.Compiled{Engine: archconform.EngineVersion}, Components: []projectcontext.Component{
		{ID: "app", Paths: []string{"*"}},
		{ID: "lib", Paths: []string{"lib"}},
	}}
	r, err := archconform.CheckExtraction(c, x)
	if err != nil {
		t.Fatal(err)
	}
	sites := x.Files["main.go"].Imports
	if len(sites) != 1 || sites[0].External || sites[0].Unknown == "" || r.Status != archconform.Partial || r.UnknownCounts[archconform.KindUnresolvedImport] != 1 {
		t.Fatalf("status %s, sites %+v, unknowns %+v", r.Status, sites, r.Unknown)
	}
}

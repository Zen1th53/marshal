//go:build !governed

package app

import (
	"strings"
	"testing"

	"github.com/Zen1th53/marshal/internal/archconform"
	"github.com/Zen1th53/marshal/internal/marshal"
	"github.com/Zen1th53/marshal/internal/projectcontext"
)

func TestArchitectureGateDetectsEmptiedSourcePartWithReadme(t *testing.T) {
	dir, base := gateChangesFixture(t, map[string]string{
		"go.mod": "module example.com/app\n", "api/handler.go": "package api\n", "api/README.md": "# API\n",
	})
	gitTest(t, dir, "rm", "api/handler.go")
	gitTest(t, dir, "commit", "-qm", "remove the API")
	gate := exactGateFor(t, dir, base, projectcontext.Component{ID: "api", Paths: []string{"api"}, SourceFiles: 1})
	if len(gate.Findings) != 1 || gate.Findings[0].Kind != archconform.KindEmptiedPart || gate.Findings[0].Part != "api" {
		t.Fatalf("README kept a part with no source from being emptied: %+v", gate)
	}
}

func TestArchitectureHandInDetectsEmptiedSourcePartWithReadme(t *testing.T) {
	r, dir := conformanceRuntime(t, true)
	s := &MarshalService{runtime: r, Repository: dir}
	writeRepoFile(t, dir, "internal/api/README.md", "# API\n")
	gitTest(t, dir, "add", "internal/api/README.md")
	gitTest(t, dir, "commit", "-qm", "document the API")
	base := gitTest(t, dir, "rev-parse", "HEAD")
	next := compiledRevision(t, r)
	next.Components[0].SourceFiles = 1
	acceptWatchContract(t, r, next, "source-count")
	gitTest(t, dir, "rm", "internal/api/h.go")
	gitTest(t, dir, "commit", "-qm", "remove the API")
	head := gitTest(t, dir, "rev-parse", "HEAD")
	err := autoHandIn(t, s, marshal.Task{BaseCommit: base, Components: []string{"api"}}, marshal.HandIn{ResultCommit: head, FilesTouched: []string{"internal/api/h.go"}})
	if err == nil || !strings.Contains(err.Error(), "part api has no file left") {
		t.Fatalf("hand-in with only the README left: %v", err)
	}
}

func TestArchitectureGateDetectsSourcePartEmptiedByScopeChange(t *testing.T) {
	dir, base := gateChangesFixture(t, map[string]string{
		"go.mod": "module example.com/app\n", "vendor/dep.go": "package dep\n",
	})
	writeRepoFile(t, dir, "vendor/modules.txt", "")
	gitTest(t, dir, "add", "vendor/modules.txt")
	gitTest(t, dir, "commit", "-qm", "mark the Go vendor tree")
	gate := exactGateFor(t, dir, base, projectcontext.Component{ID: "dep", Paths: []string{"vendor"}, SourceFiles: 1})
	if len(gate.Findings) != 1 || gate.Findings[0].Kind != archconform.KindEmptiedPart || gate.Findings[0].Part != "dep" {
		t.Fatalf("scope change emptied dep: %+v", gate)
	}
}

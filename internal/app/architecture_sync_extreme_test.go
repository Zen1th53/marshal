//go:build !governed

package app

import (
	"strings"
	"testing"

	"github.com/Zen1th53/marshal/internal/archconform"
	"github.com/Zen1th53/marshal/internal/architectureworkspace"
	"github.com/Zen1th53/marshal/internal/projectcontext"
)

// A draft is refused, by name, for every reference that does not resolve in
// the code: a source anchor, a lifecycle source and a path quoted in its
// text. With references that resolve it is admitted.
func TestSubmitRefusesReferencesThatDoNotResolveByName(t *testing.T) {
	r, _, draft := compileFixture(t)
	ctx := t.Context()
	draft.SourceAnchors = []string{"internal/store/s.go#X the only row", "internal/store/s.go:1 package store", "internal/store"}
	draft.Logic = []projectcontext.Lifecycle{{ID: "request", Component: "api", Source: "internal/store/s.go#X",
		Steps:       []projectcontext.LifecycleStep{{ID: "start", Label: "Request", Kind: "start", Lane: "api", Order: 1}, {ID: "end", Label: "Answer", Kind: "end", Lane: "api", Order: 2}},
		Transitions: []projectcontext.LifecycleEdge{{ID: "e1", From: "start", To: "end"}}}}
	contractPart(&draft, "api").Responsibility = "HTTP handlers in `internal/api/h.go`"
	compiled, compilation := compileDraft(t, r, draft)
	if err := r.ValidateCompiledProjectContract(ctx, compiled, compilation); err != nil {
		t.Fatalf("resolving references were refused: %v", err)
	}

	draft.SourceAnchors = []string{"internal/store/s.go#Gone", "internal/api/missing.go#Y", "the api is small"}
	draft.Logic[0].Source = "internal/api/flow.go"
	contractPart(&draft, "api").Responsibility = "HTTP handlers in `internal/api/handlers/`"
	compiled, compilation = compileDraft(t, r, draft)
	err := r.ValidateCompiledProjectContract(ctx, compiled, compilation)
	if err == nil {
		t.Fatal("references that do not resolve were admitted")
	}
	for _, want := range []string{`source anchor "internal/store/s.go#Gone": internal/store/s.go declares no Gone`, `source anchor "internal/api/missing.go#Y": no such file`,
		`source anchor "the api is small": it names no path`, `source of lifecycle request "internal/api/flow.go": no such file`,
		"the responsibility of api names `internal/api/handlers`, which is not in the project"} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("refusal does not name %q:\n%v", want, err)
		}
	}
}

// A dependency the accepted architecture declares and the code no longer
// uses is out of date, not a failure: it is counted for the owner and the
// status stays what it was.
func TestUnusedDependencyIsCountedAndChangesNoStatus(t *testing.T) {
	r, dir, draft := compileFixture(t)
	ctx := t.Context()
	compiled, _ := compileDraft(t, r, draft)
	acceptWatchContract(t, r, compiled, "sync")
	before, err := r.ArchitectureConformance(ctx, "HEAD")
	if err != nil || before.SyncCount != 0 {
		t.Fatalf("base: %+v %v", before, err)
	}
	// The only import behind api -> store goes away.
	writeRepoFile(t, dir, "internal/api/h.go", "package api\n\nvar Y = 1\n")
	gitTest(t, dir, "commit", "-qam", "api no longer uses the store")
	after, err := r.ArchitectureConformance(ctx, "HEAD")
	if err != nil {
		t.Fatal(err)
	}
	if after.SyncCount != 1 || len(after.Sync) != 1 || after.Sync[0].Kind != archconform.KindUnusedDependency || after.Sync[0].Part != "api" || after.Sync[0].Uses != "store" {
		t.Fatalf("sync = %+v (%d)", after.Sync, after.SyncCount)
	}
	if after.Status != before.Status || after.Failures != before.Failures {
		t.Fatalf("a sync item changed the verdict: %s/%d -> %s/%d", before.Status, before.Failures, after.Status, after.Failures)
	}
	drift := architectureDrift(after, nil, architectureworkspace.Records{})
	if drift.Sync != 1 || drift.State == architectureworkspace.DriftDrifted {
		t.Fatalf("drift = %+v", drift)
	}
}

// A part that had source when it was accepted and has none now is a failure
// of the whole-tree check, whatever other file is still in its folder.
func TestEmptiedPartFailsTheWholeTreeCheck(t *testing.T) {
	r, dir, draft := compileFixture(t)
	ctx := t.Context()
	compiled, _ := compileDraft(t, r, draft)
	acceptWatchContract(t, r, compiled, "emptied")
	gitTest(t, dir, "rm", "-q", ".tools/gen.py")
	writeRepoFile(t, dir, ".tools/NOTES.md", "kept\n")
	gitTest(t, dir, "add", ".tools/NOTES.md")
	gitTest(t, dir, "commit", "-qm", "the scripts are gone")
	report, err := r.ArchitectureCheck(ctx, "HEAD")
	if err != nil {
		t.Fatal(err)
	}
	var kinds []string
	for _, f := range report.Findings {
		kinds = append(kinds, f.Kind+" "+f.Part)
	}
	if report.Status != archconform.Drifted || strings.Join(kinds, "; ") != "emptied_part tools" {
		t.Fatalf("emptied part: %s %v", report.Status, kinds)
	}
}

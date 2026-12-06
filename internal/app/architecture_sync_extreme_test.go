//go:build !governed

package app

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Zen1th53/marshal/internal/archconform"
	"github.com/Zen1th53/marshal/internal/architectureworkspace"
	"github.com/Zen1th53/marshal/internal/archtree"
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
	if offer := architectureDrift(before, nil, architectureworkspace.Records{}).Revision; offer != nil {
		t.Fatalf("a revision offered with nothing to settle: %+v", offer)
	}
	drift := architectureDrift(after, nil, architectureworkspace.Records{})
	if drift.Sync != 1 || drift.State == architectureworkspace.DriftDrifted {
		t.Fatalf("drift = %+v", drift)
	}
	// The Web offers the revision Marshal can write from the code.
	if offer := drift.Revision; offer == nil || *offer != (architectureworkspace.RevisionOffer{Unused: 1}) {
		t.Fatalf("offer = %+v", offer)
	}
}

// The offer counts what a generated revision would settle and leaves a new
// use to the owner; a legacy architecture is offered its adoption.
func TestRevisionOfferCountsWhatTheCheckFound(t *testing.T) {
	r, dir, draft := compileFixture(t)
	ctx := t.Context()
	legacy, err := r.ArchitectureConformance(ctx, "HEAD")
	if err != nil || !legacy.Legacy {
		t.Fatalf("the fixture's architecture is legacy: %+v %v", legacy.Legacy, err)
	}
	if offer := architectureDrift(legacy, nil, architectureworkspace.Records{}).Revision; offer == nil || *offer != (architectureworkspace.RevisionOffer{Adoption: true}) {
		t.Fatalf("legacy offer = %+v", offer)
	}
	compiled, _ := compileDraft(t, r, draft)
	acceptWatchContract(t, r, compiled, "offer")
	// The store starts using the API from two files, a folder nobody owns
	// appears, and the scripts are gone.
	writeRepoFile(t, dir, "internal/store/s.go", storeUsesAPI)
	writeRepoFile(t, dir, "internal/store/t.go", "package store\n\nimport \"example.com/shop/internal/api\"\n\nvar T = api.Y\n")
	writeRepoFile(t, dir, "jobs/run.go", "package jobs\n")
	gitTest(t, dir, "rm", "-q", ".tools/gen.py")
	gitTest(t, dir, "add", "internal/store", "jobs")
	gitTest(t, dir, "commit", "-qm", "rewire")
	report, err := r.ArchitectureConformance(ctx, "HEAD")
	if err != nil {
		t.Fatal(err)
	}
	if report.NewUses != 1 || report.FailureCounts[archconform.KindUndeclaredDependency] != 2 {
		t.Fatalf("new uses = %d, counts %v", report.NewUses, report.FailureCounts)
	}
	offer := architectureDrift(report, nil, architectureworkspace.Records{}).Revision
	if offer == nil || *offer != (architectureworkspace.RevisionOffer{NewUses: 1, Unowned: 1, Emptied: 1}) {
		t.Fatalf("offer = %+v", offer)
	}
	// A check that could not run offers nothing.
	if d := architectureDrift(report, errors.New("no check"), architectureworkspace.Records{}); d.Revision != nil {
		t.Fatalf("offer without a check: %+v", d.Revision)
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

func TestArchitectureSyncReportsWhyItKeptAnUnreadDependency(t *testing.T) {
	r, dir, draft := compileFixture(t)
	const file = "internal/store/s.go"
	writeRepoFile(t, dir, file, storeUsesAPI)
	compiled, _ := compileDraft(t, r, draft)
	acceptWatchContract(t, r, compiled, "compiled")
	if err := os.Truncate(filepath.Join(dir, file), archtree.ImportByteLimit+1); err != nil {
		t.Fatal(err)
	}

	out, err := r.ProjectGeneratedRevision(t.Context(), SyncLaunch, nil)
	if err != nil || out.Status != archconform.Partial || len(out.Dropped) != 0 ||
		!strings.Contains(contractUses(out.Contract), "store -> api") {
		t.Fatalf("oversized import evidence: status=%s dropped=%v err=%v", out.Status, out.Dropped, err)
	}
	for _, f := range out.Unknown {
		if f.Kind == archconform.KindUnread && f.File == file && f.Reason == archtree.LargerThan(archtree.ImportByteLimit) {
			return
		}
	}
	t.Fatalf("revision omitted the unread reason: %+v", out.Unknown)
}

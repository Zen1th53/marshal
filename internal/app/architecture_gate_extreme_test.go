//go:build !governed

package app

import (
	"database/sql"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Zen1th53/marshal/internal/architectureworkspace"
	"github.com/Zen1th53/marshal/internal/marshal"
	"github.com/Zen1th53/marshal/internal/projectcontext"
)

func manualRun() marshal.Run {
	return marshal.Run{Settings: marshal.Settings{WorkMode: marshal.WorkModeManual}}
}

func warnRun() marshal.Run {
	run := marshal.Run{}
	run.Settings.ReviewPolicy.Conformance = marshal.ConformanceWarn
	return run
}

// corruptAcceptedArchitecture makes the accepted contract unreadable: its
// active record names another storage project.
func corruptAcceptedArchitecture(t *testing.T, r *Runtime) {
	t.Helper()
	db, err := sql.Open("sqlite", r.layout.Database)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if _, err := db.Exec(`UPDATE extreme_project_contract_active SET storage_project_id='another-project'`); err != nil {
		t.Fatal(err)
	}
	if _, err := r.store.ReadAcceptedProjectContract(t.Context(), r.ProjectContractBinding()); err == nil || errors.Is(err, projectcontext.ErrReviewPending) {
		t.Fatalf("corruption did not make the contract unreadable: %v", err)
	}
}

// Fault injection: an unreadable accepted architecture blocks an Auto
// hand-in instead of passing it with no findings. Warn and Manual record it.
func TestHandInFailsClosedOnUnreadableArchitecture(t *testing.T) {
	r, dir := conformanceRuntime(t, true)
	s := &MarshalService{runtime: r, Repository: dir}
	head := gitTest(t, dir, "rev-parse", "HEAD")
	task := marshal.Task{PlanTaskID: "t1", Components: []string{"api"}}
	handIn := marshal.HandIn{ResultCommit: head, FilesTouched: []string{"internal/api/h.go"}}
	if _, err := s.architectureHandInForRun(t.Context(), marshal.Run{}, task, handIn); err != nil {
		t.Fatalf("conforming hand-in refused: %v", err)
	}
	corruptAcceptedArchitecture(t, r)
	_, err := s.architectureHandInForRun(t.Context(), marshal.Run{}, task, handIn)
	if err == nil || !strings.Contains(err.Error(), "cannot be read") {
		t.Fatalf("unreadable architecture passed an Auto hand-in: %v", err)
	}
	if err := autoHandIn(t, s, task, handIn); err == nil {
		t.Fatal("unreadable architecture passed the plain hand-in check")
	}
	for name, run := range map[string]marshal.Run{"warn": warnRun(), "manual": manualRun()} {
		outcome, err := s.architectureHandInForRun(t.Context(), run, task, handIn)
		if err != nil || len(outcome.Findings) != 1 || !strings.Contains(outcome.Findings[0], "cannot be read") {
			t.Fatalf("%s: outcome %+v, err %v", name, outcome, err)
		}
	}
}

// A project with no accepted architecture yet has nothing to check: that is
// its own state, not a failure and not a pass of a real check.
func TestHandInWithNoArchitectureIsItsOwnState(t *testing.T) {
	ctx := t.Context()
	repo := runtimeRepo(t)
	if _, err := Bootstrap(ctx, repo.Path()); err != nil {
		t.Fatal(err)
	}
	r, err := OpenWithOptions(ctx, repo.Path(), Options{})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { r.Close() })
	s := &MarshalService{runtime: r, Repository: r.ProjectRoot()}
	head := gitTest(t, r.ProjectRoot(), "rev-parse", "HEAD")
	outcome, err := s.architectureHandInForRun(ctx, marshal.Run{}, marshal.Task{}, marshal.HandIn{ResultCommit: head, FilesTouched: []string{"x.go"}})
	if err != nil || !outcome.NoArchitecture || len(outcome.Findings) != 0 {
		t.Fatalf("outcome %+v, err %v", outcome, err)
	}
	gate, err := r.checkArchitectureChange(ctx, r.ProjectRoot(), head, head)
	if err != nil || !gate.NoArchitecture {
		t.Fatalf("gate %+v, err %v", gate, err)
	}
	if err := r.recordArchitectureCommit(ctx, r.ProjectRoot(), head, "delivered", ""); err != nil {
		t.Fatalf("no architecture is not a binding failure: %v", err)
	}
}

// Fault injection: a contract that declares no dependency at all no longer
// lets a cross-part import pass. The hand-in is returned and names how to
// fix the legacy architecture.
func TestEmptyDependencyContractBlocksCrossPartImport(t *testing.T) {
	r, dir := conformanceRuntime(t, false)
	s := &MarshalService{runtime: r, Repository: dir}
	head := gitTest(t, dir, "rev-parse", "HEAD")
	task := marshal.Task{Components: []string{"api"}}
	handIn := marshal.HandIn{ResultCommit: head, FilesTouched: []string{"internal/api/h.go"}}
	err := autoHandIn(t, s, task, handIn)
	if err == nil || !strings.Contains(err.Error(), "part api uses part store") || !strings.Contains(err.Error(), "declares no dependency between its parts") {
		t.Fatalf("cross-part import in a legacy contract: %v", err)
	}
	// The legacy opt-out is the warn policy: recorded, not returned.
	outcome, err := s.architectureHandInForRun(t.Context(), warnRun(), task, handIn)
	if err != nil || len(outcome.Findings) == 0 {
		t.Fatalf("warn: outcome %+v, err %v", outcome, err)
	}
}

// On a legacy architecture a use of another part that was already there is
// a recorded finding, not a returned task; a use the task adds is returned.
func TestLegacyContractReturnsOnlyAddedCrossPartUses(t *testing.T) {
	r, dir := conformanceRuntime(t, false)
	s := &MarshalService{runtime: r, Repository: dir}
	base := gitTest(t, dir, "rev-parse", "HEAD")
	h, err := os.ReadFile(filepath.Join(dir, "internal/api/h.go"))
	if err != nil {
		t.Fatal(err)
	}
	writeRepoFile(t, dir, "internal/api/h.go", string(h)+"\n// unrelated edit\n")
	gitTest(t, dir, "commit", "-am", "unrelated edit beside an old use")
	edited := gitTest(t, dir, "rev-parse", "HEAD")
	task := marshal.Task{Components: []string{"api"}, BaseCommit: base}
	if err := autoHandIn(t, s, task, marshal.HandIn{ResultCommit: edited, FilesTouched: []string{"internal/api/h.go"}}); err != nil {
		t.Fatalf("an old use returned the task: %v", err)
	}
	writeRepoFile(t, dir, "internal/store/s.go", "package store\nimport \"example.com/shop/internal/api\"\nvar X = 1\nvar _ = api.Y\n")
	gitTest(t, dir, "commit", "-am", "store starts using api")
	added := gitTest(t, dir, "rev-parse", "HEAD")
	task = marshal.Task{Components: []string{"store"}, BaseCommit: edited}
	err = autoHandIn(t, s, task, marshal.HandIn{ResultCommit: added, FilesTouched: []string{"internal/store/s.go"}})
	if err == nil || !strings.Contains(err.Error(), "part store uses part api") {
		t.Fatalf("an added use passed: %v", err)
	}
}

// Manual mode stays free: drift is recorded and flagged on the Board, never
// returned. The same drift returns an Auto hand-in.
func TestManualHandInRecordsDriftWithoutBlocking(t *testing.T) {
	r, dir := conformanceRuntime(t, true)
	s := &MarshalService{runtime: r, Repository: dir}
	writeRepoFile(t, dir, "internal/store/s.go", "package store\nimport \"example.com/shop/internal/api\"\nvar X = 1\nvar _ = api.Y\n")
	gitTest(t, dir, "commit", "-am", "store uses api")
	head := gitTest(t, dir, "rev-parse", "HEAD")
	task := marshal.Task{PlanTaskID: "manual-1", Components: []string{"store"}}
	handIn := marshal.HandIn{ResultCommit: head, FilesTouched: []string{"internal/store/s.go"}}
	if _, err := s.architectureHandInForRun(t.Context(), marshal.Run{}, task, handIn); err == nil {
		t.Fatal("Auto hand-in with drift passed")
	}
	before, err := r.ArchitectureWorkspace(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	if before.Drift == nil || before.Drift.ManualFindings != 0 {
		t.Fatalf("drift before Manual = %+v", before.Drift)
	}
	outcome, err := s.architectureHandInForRun(t.Context(), manualRun(), task, handIn)
	if err != nil {
		t.Fatalf("Manual hand-in blocked: %v", err)
	}
	if !outcome.RecordOnly || outcome.Policy != marshal.ConformanceWarn || len(outcome.Findings) == 0 || !strings.Contains(outcome.Findings[0], "uses part api") {
		t.Fatalf("Manual outcome = %+v", outcome)
	}
	snapshot, err := r.ArchitectureWorkspace(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	if snapshot.Drift == nil || snapshot.Drift.State != architectureworkspace.DriftDrifted || snapshot.Drift.ManualFindings == 0 {
		t.Fatalf("Board badge after Manual drift = %+v", snapshot.Drift)
	}
	found := false
	for _, f := range snapshot.Findings["store"] {
		found = found || strings.Contains(f.Title, "uses part api")
	}
	if !found {
		t.Fatalf("Manual drift is not a finding row: %+v", snapshot.Findings)
	}
	// The owner closes the finding on the Board; the Manual flag clears.
	records, err := r.store.ReadArchitectureWorkspace(t.Context(), r.ProjectID())
	if err != nil {
		t.Fatal(err)
	}
	for id, f := range records.Findings {
		if strings.Contains(f.Title, "uses part api") {
			if records, err = r.store.SetArchitectureFindingStatus(t.Context(), r.ProjectID(), id, "fixed", "fixed in a later commit", records.Revision); err != nil {
				t.Fatal(err)
			}
		}
	}
	gitTest(t, dir, "revert", "--no-edit", "HEAD")
	snapshot, err = r.ArchitectureWorkspace(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	if snapshot.Drift.State != architectureworkspace.DriftPartial || snapshot.Drift.ManualFindings != 0 {
		t.Fatalf("badge after the owner closed the drift = %+v", snapshot.Drift)
	}
	// Off stays off, in Manual too.
	off := manualRun()
	off.Settings.ReviewPolicy.Conformance = marshal.ConformanceOff
	if outcome, err := s.architectureHandInForRun(t.Context(), off, task, handIn); err != nil || !outcome.Omitted {
		t.Fatalf("off: %+v %v", outcome, err)
	}
}

// A task that names no part, and whose files belong to none, keeps a write
// limit: it may write files no part owns, never a part's files.
func TestHandInTaskWithNoPartCannotWritePartFiles(t *testing.T) {
	r, dir := conformanceRuntime(t, true)
	s := &MarshalService{runtime: r, Repository: dir}
	base := gitTest(t, dir, "rev-parse", "HEAD")
	writeRepoFile(t, dir, "internal/api/h.go", "package api\nimport \"example.com/shop/internal/store\"\nvar _ = store.X\nvar Y = 2\n")
	writeRepoFile(t, dir, "NOTES.md", "notes\n")
	gitTest(t, dir, "add", "-A", "internal/api/h.go", "NOTES.md")
	gitTest(t, dir, "commit", "-m", "edit")
	head := gitTest(t, dir, "rev-parse", "HEAD")
	task := marshal.Task{PlanTaskID: "loose", BaseCommit: base, Files: []string{"NOTES.md"}}
	err := autoHandIn(t, s, task, marshal.HandIn{ResultCommit: head, FilesTouched: []string{"internal/api/h.go", "NOTES.md"}})
	if err == nil || !strings.Contains(err.Error(), "internal/api/h.go belongs to part api, but this task names no part") {
		t.Fatalf("partless task wrote a part's file: %v", err)
	}
	if err := autoHandIn(t, s, task, marshal.HandIn{ResultCommit: head, FilesTouched: []string{"NOTES.md"}}); err != nil {
		t.Fatalf("partless task refused an unowned file: %v", err)
	}
}

// Deleting the last file of a part is drift: the part still stands in the
// accepted architecture.
func TestHandInThatEmptiesAPartIsReturned(t *testing.T) {
	r, dir := conformanceRuntime(t, true)
	s := &MarshalService{runtime: r, Repository: dir}
	base := gitTest(t, dir, "rev-parse", "HEAD")
	gitTest(t, dir, "rm", "-q", "internal/store/s.go")
	gitTest(t, dir, "commit", "-m", "drop store")
	head := gitTest(t, dir, "rev-parse", "HEAD")
	task := marshal.Task{PlanTaskID: "drop", BaseCommit: base, Components: []string{"store"}}
	err := autoHandIn(t, s, task, marshal.HandIn{ResultCommit: head, FilesTouched: []string{"internal/store/s.go"}})
	if err == nil || !strings.Contains(err.Error(), "part store has no file left") {
		t.Fatalf("emptied part passed: %v", err)
	}
}

// twoLaneFixture is a run base whose go.mod names another module path, and
// two lanes from it: lane "mod" moves the module path to example.com/shop,
// lane "use" makes store import api by that path. Each passes its own
// production hand-in check (before the move, the import is not the
// project's own); together they form the forbidden store -> api use.
func twoLaneFixture(t *testing.T) (*Runtime, *MarshalService, marshal.Run, string) {
	t.Helper()
	r, dir := conformanceRuntime(t, true)
	writeRepoFile(t, dir, "go.mod", "module example.com/old\n\ngo 1.26\n")
	gitTest(t, dir, "commit", "-am", "base under another module path")
	base := gitTest(t, dir, "rev-parse", "HEAD")
	writeRepoFile(t, dir, "go.mod", "module example.com/shop\n\ngo 1.26\n")
	gitTest(t, dir, "commit", "-am", "lane mod")
	mod := gitTest(t, dir, "rev-parse", "HEAD")
	gitTest(t, dir, "reset", "-q", "--hard", base)
	writeRepoFile(t, dir, "internal/store/s.go", storeUsesAPI)
	gitTest(t, dir, "commit", "-am", "lane use")
	use := gitTest(t, dir, "rev-parse", "HEAD")
	gitTest(t, dir, "reset", "-q", "--hard", base)
	s := &MarshalService{runtime: r, Repository: dir, Store: r.store, Worktrees: t.TempDir()}
	run := marshal.Run{BaseCommit: base, Tasks: []marshal.Task{
		{PlanTaskID: "mod", BaseCommit: base, ResultCommit: mod, State: marshal.Accepted, Components: []string{"api"}},
		{PlanTaskID: "use", BaseCommit: base, ResultCommit: use, State: marshal.Accepted, Components: []string{"store"}},
	}}
	run.Settings.ReviewPolicy.CrossReview = marshal.CrossReviewOff
	for i, task := range run.Tasks {
		h := marshal.HandIn{BaseCommit: base, ResultCommit: task.ResultCommit, FilesTouched: []string{map[int]string{0: "go.mod", 1: "internal/store/s.go"}[i]}}
		if _, err := s.architectureHandInForRun(t.Context(), run, task, h); err != nil {
			t.Fatalf("lane %s alone must pass its hand-in: %v", task.PlanTaskID, err)
		}
	}
	return r, s, run, base
}

// Fault injection: two lanes that only together form a forbidden use are
// caught at the staged merge, whichever lane merges second.
func TestStagedMergeCatchesTwoLanesFormingForbiddenUse(t *testing.T) {
	for _, order := range [][2]int{{0, 1}, {1, 0}} {
		r, s, run, base := twoLaneFixture(t)
		first, second := order[0], order[1]
		in, refusal, err := s.stageMergeCandidate(t.Context(), "run", run, 1, first, base, "integration")
		if err != nil || refusal != "" {
			t.Fatalf("first lane %s: refusal %q err %v", run.Tasks[first].PlanTaskID, refusal, err)
		}
		if in.ArchitectureContract == "" || in.ArchitectureReceipt == "" {
			t.Fatalf("merge intent carries no architecture binding: %+v", in)
		}
		if reason := s.architectureIntentCurrentEdition(t.Context(), run, in); reason != "" {
			t.Fatalf("fresh intent is not current: %s", reason)
		}
		if reason := s.architectureReceiptCurrentEdition(t.Context(), run, in); reason != "" {
			t.Fatalf("fresh intent is not current: %s", reason)
		}
		run.Tasks[first].State = marshal.Merged
		_, refusal, err = s.stageMergeCandidate(t.Context(), "run", run, 2, second, in.Candidate, "integration")
		if err != nil {
			t.Fatal(err)
		}
		if !strings.Contains(refusal, "does not match the accepted architecture") || !strings.Contains(refusal, "part store uses part api") {
			t.Fatalf("second lane %s merged a forbidden use: %q", run.Tasks[second].PlanTaskID, refusal)
		}
		// The refusal is recorded on the Board.
		snapshot, err := r.ArchitectureWorkspace(t.Context())
		if err != nil {
			t.Fatal(err)
		}
		recorded := false
		for _, f := range snapshot.Findings["store"] {
			for _, p := range f.Provenance {
				recorded = recorded || strings.HasPrefix(p.Delivery, "merge-")
			}
		}
		if !recorded {
			t.Fatalf("merge drift not recorded: %+v", snapshot.Findings["store"])
		}
		// Manual records the same drift and never refuses the merge.
		manual := run
		manual.Settings.WorkMode = marshal.WorkModeManual
		if _, refusal, err = s.stageMergeCandidate(t.Context(), "run", manual, 2, second, in.Candidate, "integration"); err != nil || refusal != "" {
			t.Fatalf("Manual merge refused: %q %v", refusal, err)
		}
	}
}

// Drift present at the run's base is not the change's: an unrelated merge
// passes even though old code already breaks the architecture.
func TestStagedMergeIgnoresDriftAlreadyAtBase(t *testing.T) {
	r, dir := conformanceRuntime(t, true)
	writeRepoFile(t, dir, "internal/store/s.go", "package store\nimport \"example.com/shop/internal/api\"\nvar X = 1\nvar _ = api.Y\n")
	gitTest(t, dir, "commit", "-am", "old drift")
	base := gitTest(t, dir, "rev-parse", "HEAD")
	writeRepoFile(t, dir, "internal/api/more.go", "package api\nvar Z = 3\n")
	gitTest(t, dir, "add", "internal/api/more.go")
	gitTest(t, dir, "commit", "-m", "unrelated")
	result := gitTest(t, dir, "rev-parse", "HEAD")
	gitTest(t, dir, "reset", "-q", "--hard", base)
	gate, err := r.checkArchitectureChange(t.Context(), dir, base, result)
	if err != nil || len(gate.Blocking) != 0 {
		t.Fatalf("old drift blocked an unrelated change: %+v %v", gate, err)
	}
}

// An unreadable architecture or an unreadable candidate fails the merge
// closed: an error, so nothing publishes, never a pass.
func TestStagedMergeFailsClosedWhenTheCheckCannotRun(t *testing.T) {
	r, s, run, base := twoLaneFixture(t)
	if _, _, err := s.stageMergeCandidate(t.Context(), "run", run, 1, 0, base, "integration"); err != nil {
		t.Fatal(err)
	}
	if _, err := r.checkArchitectureChange(t.Context(), s.Repository, base, strings.Repeat("0", 40)); err == nil {
		t.Fatal("a missing candidate was checked as clean")
	}
	corruptAcceptedArchitecture(t, r)
	_, refusal, err := s.stageMergeCandidate(t.Context(), "run", run, 1, 0, base, "integration")
	if err == nil || refusal != "" || !strings.Contains(err.Error(), "cannot be read") {
		t.Fatalf("unreadable architecture: refusal %q err %v", refusal, err)
	}
	warn := run
	warn.Settings.ReviewPolicy.Conformance = marshal.ConformanceWarn
	if _, refusal, err = s.stageMergeCandidate(t.Context(), "run", warn, 1, 0, base, "integration"); err != nil || refusal != "" {
		t.Fatalf("warn policy blocked: %q %v", refusal, err)
	}
}

// A journaled merge checked against one architecture is not current once
// another architecture is accepted.
func TestMergeIntentNamesTheArchitectureItWasCheckedAgainst(t *testing.T) {
	_, s, run, _ := twoLaneFixture(t)
	in := &marshal.MergeIntent{ArchitectureContract: "sha256:another"}
	if reason := s.architectureIntentCurrentEdition(t.Context(), run, in); reason != "the accepted architecture changed" {
		t.Fatalf("reason = %q", reason)
	}
	// An intent staged with no architecture (or by an earlier build) is
	// stale in an Auto run under enforce once an architecture is accepted;
	// Manual, off and warn bound nothing and stay current.
	if reason := s.architectureIntentCurrentEdition(t.Context(), run, &marshal.MergeIntent{}); reason != "the accepted architecture changed" {
		t.Fatalf("an unbound Auto intent: %q", reason)
	}
	off := run
	off.Settings.ReviewPolicy.Conformance = marshal.ConformanceOff
	for name, r := range map[string]marshal.Run{"manual": manualRun(), "warn": warnRun(), "off": off} {
		if reason := s.architectureIntentCurrentEdition(t.Context(), r, &marshal.MergeIntent{}); reason != "" {
			t.Fatalf("%s: an unbound intent is stale: %q", name, reason)
		}
	}
	// A receipt that the check no longer gives is stale too.
	if reason := s.architectureReceiptCurrentEdition(t.Context(), run, &marshal.MergeIntent{Candidate: run.Tasks[0].ResultCommit, ArchitectureReceipt: "sha256:forged"}); reason == "" {
		t.Fatal("a forged receipt was current")
	}
}

// Delivery checks the whole run before the target moves: Auto stops with a
// reason the Board shows, Manual only records.
func TestDeliveryGateStopsDriftedAutoDelivery(t *testing.T) {
	_, s, run, _ := twoLaneFixture(t)
	dir := s.Repository
	gitTest(t, dir, "merge", "-q", "--no-edit", run.Tasks[0].ResultCommit)
	gitTest(t, dir, "merge", "-q", "--no-edit", run.Tasks[1].ResultCommit)
	head := gitTest(t, dir, "rev-parse", "HEAD")
	err := s.architectureDeliveryGate(t.Context(), run, head)
	var stop *DeliveryStopError
	if !errors.As(err, &stop) || !strings.Contains(stop.Reason, "part store uses part api") {
		t.Fatalf("drifted delivery: %v", err)
	}
	if err := s.architectureDeliveryGate(t.Context(), manualRun(), head); err != nil {
		t.Fatalf("Manual delivery blocked: %v", err)
	}
	if err := s.architectureDeliveryGate(t.Context(), run, run.Tasks[0].ResultCommit); err != nil {
		t.Fatalf("clean delivery blocked: %v", err)
	}
}

// A binding that cannot be recorded is not dropped: it is returned and kept
// as a project event.
func TestArchitectureBindingErrorIsRecorded(t *testing.T) {
	r, dir := conformanceRuntime(t, true)
	err := r.recordArchitectureCommit(t.Context(), dir, strings.Repeat("0", 40), "delivered", "")
	if err == nil || !strings.Contains(err.Error(), "architecture binding for delivered commit") {
		t.Fatalf("binding error = %v", err)
	}
	events, err := r.store.ListEvents(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	found := false
	for _, e := range events {
		found = found || e.Type == "ARCHITECTURE_BINDING_NOT_RECORDED"
	}
	if !found {
		t.Fatal("binding failure left no event")
	}
	if err := r.recordArchitectureCommit(t.Context(), dir, "", "merged", "t1"); err != nil {
		t.Fatalf("a good binding failed: %v", err)
	}
}

// Fault injection: a final architecture review whose file-line cite does not
// resolve to a line of a plain file at the reviewed head is refused; the
// cites that hold are passed on to the store as the only citation evidence.
func TestArchitectureReviewCitesMustResolve(t *testing.T) {
	workspace := t.TempDir()
	gitTest(t, workspace, "init", "-q")
	writeRepoFile(t, workspace, "calc.py", "def add(a, b):\n    return a + b\n")
	writeRepoFile(t, workspace, "pkg/x.go", "package pkg\n")
	if err := os.Symlink("calc.py", filepath.Join(workspace, "link.py")); err != nil {
		t.Fatal(err)
	}
	gitTest(t, workspace, "add", "-A")
	gitTest(t, workspace, "commit", "-q", "-m", "reviewed")
	head := gitTest(t, workspace, "rev-parse", "HEAD")
	// A later working-tree edit is not the reviewed source.
	writeRepoFile(t, workspace, "calc.py", "def add(a, b):\n    return a + b\n\n\n\n")
	resolved, err := verifyArchitectureCites(t.Context(), workspace, head, [][]string{{"calc.py:2", "workspace:tree", "pkg"}, {"pkg/x.go:1", "calc.py:1-2", "calc.py:2", "evidence:runtime-check"}})
	if err != nil {
		t.Fatalf("real cites refused: %v", err)
	}
	if strings.Join(resolved, " ") != "calc.py:1-2 calc.py:2 pkg/x.go:1" {
		t.Fatalf("resolved = %v", resolved)
	}
	for _, fake := range []string{"invented.go:1", "calc.py:3", "calc.py:1-9", "link.py:1", "pkg/x.go:2", "pkg/missing.go:1", "calc.py:0", "calc.py:2-1"} {
		if _, err := verifyArchitectureCites(t.Context(), workspace, head, [][]string{{"calc.py:1"}, {"workspace:tree", fake}}); err == nil {
			t.Errorf("fake cite %s accepted", fake)
		}
	}
	if _, err := verifyArchitectureCites(t.Context(), workspace, "", [][]string{{"calc.py:1"}}); err == nil {
		t.Error("a cite with no reviewed commit was accepted")
	}
}

func TestArchitectureGateRechecksSourceLinkWhenTargetChanges(t *testing.T) {
	r, dir, draft := compileFixture(t)
	writeRepoFile(t, dir, "internal/store/body.inc", "package store\n")
	if err := os.Symlink("body.inc", filepath.Join(dir, "internal/store/link.go")); err != nil {
		t.Fatal(err)
	}
	gitTest(t, dir, "add", "internal/store/body.inc", "internal/store/link.go")
	gitTest(t, dir, "commit", "-qm", "add source link")
	accepted, _ := compileDraft(t, r, draft)
	acceptWatchContract(t, r, accepted, "compiled")
	base := gitTest(t, dir, "rev-parse", "HEAD")

	writeRepoFile(t, dir, "internal/store/body.inc", storeUsesAPI)
	gitTest(t, dir, "commit", "-qam", "edit only the link target")
	head := gitTest(t, dir, "rev-parse", "HEAD")
	gate, err := r.checkArchitectureChange(t.Context(), dir, base, head)
	if err != nil || !strings.Contains(strings.Join(gate.Blocking, "\n"), "internal/store/link.go") {
		t.Fatalf("link dependency missed: %v %v", gate.Blocking, err)
	}
}

func TestArchitectureGateChecksSourceNewlyInScopeAfterVendorMarkerRemoval(t *testing.T) {
	r, dir, draft := compileFixture(t)
	writeRepoFile(t, dir, "vendor/modules.txt", "# example.org/lib v1.0.0\n")
	writeRepoFile(t, dir, "vendor/lib/v.go", "package lib\n")
	gitTest(t, dir, "add", "vendor")
	gitTest(t, dir, "commit", "-qm", "add vendor tree")
	accepted, _ := compileDraft(t, r, draft)
	acceptWatchContract(t, r, accepted, "compiled")
	base := gitTest(t, dir, "rev-parse", "HEAD")

	gitTest(t, dir, "rm", "vendor/modules.txt")
	gitTest(t, dir, "commit", "-qm", "remove vendor marker")
	head := gitTest(t, dir, "rev-parse", "HEAD")
	gate, err := r.checkArchitectureChange(t.Context(), dir, base, head)
	if err != nil || !strings.Contains(strings.Join(gate.Blocking, "\n"), "vendor/lib/v.go belongs to no part") {
		t.Fatalf("newly in-scope source missed: %v %v", gate.Blocking, err)
	}
}

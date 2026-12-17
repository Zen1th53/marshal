//go:build !governed

package app

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Zen1th53/marshal/internal/architectureworkspace"
	"github.com/Zen1th53/marshal/internal/constitution"
	"github.com/Zen1th53/marshal/internal/events"
	"github.com/Zen1th53/marshal/internal/marshal"
	"github.com/Zen1th53/marshal/internal/marshal/driver"
	"github.com/Zen1th53/marshal/internal/projectcontext"
)

// allowStoreToUseAPI accepts a revision of the conformance contract in
// which store may (allow) or may not use api.
func allowStoreToUseAPI(t *testing.T, r *Runtime, allow bool, suffix string) {
	t.Helper()
	accepted, err := r.store.ReadAcceptedProjectContract(t.Context(), r.ProjectContractBinding())
	if err != nil {
		t.Fatal(err)
	}
	next := accepted.Contract
	next.Components = append([]projectcontext.Component(nil), accepted.Contract.Components...)
	for i := range next.Components {
		if next.Components[i].ID == "store" {
			next.Components[i].Dependencies = nil
			if allow {
				next.Components[i].Dependencies = []string{"api"}
			}
		}
	}
	acceptWatchContract(t, r, next, suffix)
}

// closeFixture runs one Auto task (store starts using api, which
// the architecture allows at the time) through hand-in, review and merge.
func closeFixture(t *testing.T) (*Runtime, *MarshalService, string) {
	t.Helper()
	return closeFixtureUntil(t, true)
}

func closeFixtureUntil(t *testing.T, merge bool, configure ...func(*MarshalService)) (*Runtime, *MarshalService, string) {
	t.Helper()
	ctx := context.Background()
	r, dir := conformanceRuntime(t, true)
	compilableShopBase(t, dir)
	// The runtime's state lives in the fixture repository; keep it out of
	// the delivery's clean-checkout check.
	exclude := filepath.Join(gitTest(t, dir, "rev-parse", "--path-format=absolute", "--git-common-dir"), "info", "exclude")
	if err := os.MkdirAll(filepath.Dir(exclude), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(exclude, []byte(".marshal/\n/CAPABILITIES.yaml\n/PACK-VERSION.yaml\n/RUNTIME-VERSION.yaml\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	allowStoreToUseAPI(t, r, true, "allow")
	s := conformanceMarshalService(t, r, dir, marshal.ReviewPolicy{CrossReview: marshal.CrossReviewOff}, false)
	for _, apply := range configure {
		apply(s)
	}
	approveArchitectureFixture(t, s, "run-arch", true)
	collectArchitectureFixture(t, s)
	if verdict, err := s.Review(ctx, "run-arch", "s1", knownCharge()); err != nil || verdict != marshal.VerdictAccept {
		t.Fatalf("review: %s %v", verdict, err)
	}
	if !merge {
		return r, s, ""
	}
	if err := s.Merge(ctx, "run-arch", "s1"); err != nil {
		t.Fatal(err)
	}
	return r, s, mergedWithReceipt(t, s)
}

func approveArchitectureFixture(t *testing.T, s *MarshalService, runID string, deferArchitecture bool) marshal.Run {
	t.Helper()
	ctx := t.Context()
	model := s.Model.(marshalFakeModel)
	model.draft.Plan.ArchitectureAtDelivery = deferArchitecture
	s.Model = model
	if _, err := s.StartPlanning(ctx, runID, "store change", marshal.Budget{}); err != nil {
		t.Fatal(err)
	}
	run, err := s.Approve(ctx, runID)
	if err != nil {
		t.Fatal(err)
	}
	return run
}

func collectArchitectureFixture(t *testing.T, s *MarshalService) marshal.HandIn {
	t.Helper()
	ctx := t.Context()
	d, err := s.Dispatch(ctx, "run-arch", "s1", "update store")
	if err != nil {
		t.Fatal(err)
	}
	h, err := s.CollectHandIn(ctx, "run-arch", d)
	if err != nil {
		t.Fatal(err)
	}
	return h
}

// reviewedFixture takes the run up to an accepted task, before its merge.
func reviewedFixture(t *testing.T) (*Runtime, *MarshalService) {
	t.Helper()
	r, s, _ := closeFixtureUntil(t, false)
	return r, s
}

func pinnedArchitectureFixture(t *testing.T, allowDependency bool) (*Runtime, *MarshalService, marshal.Run, marshal.HandIn) {
	t.Helper()
	r, dir := conformanceRuntime(t, true)
	compilableShopBase(t, dir)
	if allowDependency {
		allowStoreToUseAPI(t, r, true, "allow")
	}
	s := conformanceMarshalService(t, r, dir, marshal.ReviewPolicy{
		CrossReview: marshal.CrossReviewOff,
		Conformance: marshal.ConformanceEnforce,
	}, true)
	approveArchitectureFixture(t, s, "run-arch", false)
	h := collectArchitectureFixture(t, s)
	run := loadArchRun(t, s)
	p, err := s.Store.GetPlan(t.Context(), run.PlanID, run.PlanVersion)
	if err != nil {
		t.Fatal(err)
	}
	if run.Settings.EffectiveWorkMode() != marshal.WorkModeAuto || p.ApprovedScope == nil ||
		p.ApprovedScope.RequiredProjectContract == nil || p.ArchitectureAtDelivery || p.DefersArchitecture() {
		t.Fatalf("expected an Auto approval with a pinned architecture and no deferral, got %+v", p)
	}
	return r, s, run, h
}

func TestAutoEnforcesPinnedArchitectureAtHandInAndMerge(t *testing.T) {
	_, s, run, h := pinnedArchitectureFixture(t, false)
	task := run.Tasks[0]
	const forbidden = "part store uses part api"
	if task.State != marshal.Returned || h.ConformancePolicy != marshal.ConformanceEnforce ||
		!strings.Contains(strings.Join(h.ConformanceFindings, "\n"), forbidden) {
		t.Fatalf("hand-in: state %s, policy %s, findings %v", task.State, h.ConformancePolicy, h.ConformanceFindings)
	}
	intent := marshal.MergeIntent{Candidate: h.ResultCommit}
	refusal, err := s.architectureMergeGate(t.Context(), run, task, &intent)
	if err != nil || !strings.Contains(refusal, forbidden) {
		t.Fatalf("merge gate: refusal %q, error %v", refusal, err)
	}
}

func TestAutoEnforcesPinnedArchitectureAtReviewAndJournaledMerge(t *testing.T) {
	r, s, _, _ := pinnedArchitectureFixture(t, true)
	ctx := t.Context()
	setMarshalReview(s, marshal.Review{Verdict: marshal.VerdictAccept, Reviewer: "marshal"})
	if _, err := s.Review(ctx, "run-arch", "s1", knownCharge()); err == nil || !strings.Contains(err.Error(), "architecture review incomplete") {
		t.Fatalf("review without architecture verdict: %v", err)
	}
	setMarshalReview(s, marshal.Review{Verdict: marshal.VerdictAccept, ArchitectureVerdict: "conforms", Reviewer: "marshal"})
	if verdict, err := s.Review(ctx, "run-arch", "s1", knownCharge()); err != nil || verdict != marshal.VerdictAccept {
		t.Fatalf("review with architecture verdict: %s, %v", verdict, err)
	}
	crash := injectKillPoint(s, "merge", "worktree")
	if err := s.Merge(ctx, "run-arch", "s1"); !errors.Is(err, crash) {
		t.Fatalf("fault not reached: %v", err)
	}
	run := loadArchRun(t, s)
	if run.Operation == nil || run.Operation.Merge == nil || run.Operation.Merge.ArchitectureContract == "" {
		t.Fatalf("missing journaled architecture binding: %+v", run.Operation)
	}
	intent := run.Operation.Merge
	if reason := s.architectureIntentCurrentEdition(ctx, run, intent); reason != "" {
		t.Fatalf("fresh intent is stale: %q", reason)
	}
	allowStoreToUseAPI(t, r, false, "forbid")
	if reason := s.architectureIntentCurrentEdition(ctx, run, intent); reason != "the accepted architecture changed" {
		t.Fatalf("intent after architecture revision: %q", reason)
	}
}

func mergedWithReceipt(t *testing.T, s *MarshalService) string {
	t.Helper()
	ctx := t.Context()
	merged := false
	decisions, err := s.Store.MarshalDecisions(ctx, "run-arch")
	if err != nil {
		t.Fatal(err)
	}
	for _, ev := range decisions {
		if ev.Type == events.EventTypeMarshalTaskMerged && ev.Data["architecture_receipt"] != nil && ev.Data["architecture_contract"] != nil {
			merged = true
		}
	}
	if !merged {
		t.Fatal("the merge record does not name the architecture it was checked against")
	}
	return gitTest(t, s.Repository, "rev-parse", "refs/heads/main")
}

// The delivered head is checked before the target moves: once the
// architecture no longer allows what the run built, a checks-only Auto
// delivery stops with the reason and main stays where it was.
func TestCloseStopsOnArchitectureDriftBeforeTheTargetMoves(t *testing.T) {
	r, s, main := closeFixture(t)
	if run, _, err := s.load(t.Context(), "run-arch"); err != nil || !checksOnlyDelivery(run) {
		t.Fatalf("the fixture is not a checks-only delivery: %v", err)
	}
	allowStoreToUseAPI(t, r, false, "forbid")
	err := deliverArchitectureRunAsOwner(t, r, s, "run-arch")
	var stop *DeliveryStopError
	if !errors.As(err, &stop) || !strings.Contains(stop.Reason, "part store uses part api") {
		t.Fatalf("drifted delivery: %v", err)
	}
	if got := gitTest(t, s.Repository, "rev-parse", "refs/heads/main"); got != main {
		t.Fatalf("main moved to %s on a refused delivery", got)
	}
	run, _, loadErr := s.load(t.Context(), "run-arch")
	if loadErr != nil || run.State == marshal.Closed {
		t.Fatalf("run after a refused delivery: %s %v", run.State, loadErr)
	}
	allowStoreToUseAPI(t, r, true, "owner-accepted-links")
	if err := deliverArchitectureRunAsOwner(t, r, s, "run-arch"); err != nil {
		t.Fatalf("delivery after the accepted revision: %v", err)
	}
	if got := gitTest(t, s.Repository, "rev-parse", "refs/heads/main"); got == main {
		t.Fatal("delivery after acceptance did not move main")
	}
}

// A binding that cannot be written is named in the close record instead
// of being dropped, and the delivery still completes.
func TestCloseRecordsAnArchitectureBindingFailure(t *testing.T) {
	r, s, main := closeFixture(t)
	// A held lock on the notes ref makes the binding's git note fail.
	common := gitTest(t, s.Repository, "rev-parse", "--path-format=absolute", "--git-common-dir")
	lock := filepath.Join(common, "refs", "notes", architectureNotesRef+".lock")
	if err := os.MkdirAll(filepath.Dir(lock), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(lock, nil, 0o644); err != nil {
		t.Fatal(err)
	}
	if err := deliverArchitectureRunAsOwner(t, r, s, "run-arch"); err != nil {
		t.Fatalf("delivery stopped by a binding failure: %v", err)
	}
	if got := gitTest(t, s.Repository, "rev-parse", "refs/heads/main"); got == main {
		t.Fatal("delivery did not move main")
	}
	decisions, err := s.Store.MarshalDecisions(t.Context(), "run-arch")
	if err != nil {
		t.Fatal(err)
	}
	named := false
	for _, ev := range decisions {
		if ev.Type == events.EventTypeMarshalRunClosed {
			text, _ := ev.Data["architecture_binding_error"].(string)
			named = strings.Contains(text, "git note was not written")
		}
	}
	if !named {
		t.Fatalf("the close record does not name the binding failure: %+v", decisions[len(decisions)-1])
	}
}

// Auto can recover an unpublished or published merge across an architecture
// revision. The delivery gate checks the published result.
func TestMergeRecoveryAfterArchitectureChange(t *testing.T) {
	for _, boundary := range []string{"worktree", "git"} {
		t.Run(boundary, func(t *testing.T) {
			r, s := reviewedFixture(t)
			crash := injectKillPoint(s, "merge", boundary)
			if err := s.Merge(t.Context(), "run-arch", "s1"); !errors.Is(err, crash) {
				t.Fatalf("fault not reached: %v", err)
			}
			s.lifecycleBoundary, s.AfterLifecycleEffect = nil, nil
			allowStoreToUseAPI(t, r, false, "forbid")
			if err := s.RecoverPendingOperations(t.Context()); err != nil {
				t.Fatal(err)
			}
			run, _, err := s.load(t.Context(), "run-arch")
			if err != nil {
				t.Fatal(err)
			}
			if run.Operation != nil {
				t.Fatalf("journal retained: %+v", run.Operation)
			}
			if state := run.Tasks[taskIndex(run, "s1")].State; state != marshal.Merged || run.Pause != nil {
				t.Fatalf("merge recovery blocked by architecture: %s %+v", state, run.Pause)
			}
		})
	}
}

// A real Manual chat order that makes one part use another it may not is
// built, reviewed, merged and delivered without a stop; the drift is flagged
// on the Web Board and kept out of the hand-in that feeds review turns.
func TestManualOrderDriftIsFlaggedNeverBlocking(t *testing.T) {
	// The stub reviewer reports the drift the order introduces, as a real
	// reviewer would; Manual neither returns the task for it nor puts it in
	// the chat reply.
	const mismatch = "internal/store/s.go:store uses api without a declared dependency"
	reviewStub(t, "accept", "mismatches", []string{mismatch})
	r, dir := conformanceRuntime(t, true)
	compilableShopBase(t, dir)
	exclude := filepath.Join(gitTest(t, dir, "rev-parse", "--path-format=absolute", "--git-common-dir"), "info", "exclude")
	if err := os.WriteFile(exclude, []byte(".marshal/\n/CAPABILITIES.yaml\n/PACK-VERSION.yaml\n/RUNTIME-VERSION.yaml\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	ctx := t.Context()
	rec, err := r.Store().GetMarshalSettings(ctx, r.ProjectID())
	if err != nil {
		t.Fatal(err)
	}
	rec.Value.WorkMode = marshal.WorkModeManual
	if _, _, err := r.Store().CommitMarshalSettings(ctx, r.ProjectID(), rec.Value, rec.Revision, "owner"); err != nil {
		t.Fatal(err)
	}
	local, err := r.OpenLocalControl(ctx)
	if err != nil {
		t.Fatal(err)
	}
	ctx = local.Context(ctx)
	service, err := r.MarshalWired(MarshalWiring{Provider: "codex", Approver: func(context.Context, string, string) (string, error) { return "owner", nil }})
	if err != nil {
		t.Fatal(err)
	}
	strongFixtureProviders(t, r, service, "codex")
	service.GateState = func(context.Context, string, string) (constitution.RuntimeState, error) {
		return constitution.RuntimeState{SandboxAvailable: true, NetworkEnforced: true, AuthorizedActor: true, EvidencePresent: true, EvidenceFresh: true, HarnessGovernance: constitution.GovernanceVerified}, nil
	}
	service.Drivers = map[string]driver.Driver{"codex": manualTestWorker{driver.Governed{Provider: "codex",
		Run: func(_ context.Context, req driver.Request) ([]marshal.CommandRecord, error) {
			return nil, os.WriteFile(filepath.Join(req.Worktree, "internal/store/s.go"), []byte("package store\nimport \"example.com/shop/internal/api\"\nvar X = 1\nvar _ = api.Y\n"), 0o600)
		},
		Check: func(ctx context.Context, _ driver.Request, dir, command string) marshal.CommandRecord {
			return fixtureCheckRunner(ctx, "", "", "", dir, command)
		}}}}
	order := ManualOrder{Title: "Store reads the API", Instructions: "Make the store use the API.", Acceptance: []string{"file internal/store/s.go exists"}, Files: []string{"internal/store/s.go"}, Check: "test -f internal/store/s.go"}
	result, err := r.ManualOrder(ctx, service, CommandEnvelope{ProjectID: r.ProjectIdentity(), SessionID: "session", TargetID: "GOAL-drift", IdempotencyKey: "GOAL-drift"}, "", "RUN-drift", order)
	if err != nil {
		t.Fatal(err)
	}
	stage := func(name, task string) string {
		t.Helper()
		row, err := r.Store().GetMarshalRun(ctx, r.ProjectID(), result.RunID)
		if err != nil {
			t.Fatal(err)
		}
		reply, err := r.ManualRunStage(ctx, service, result.RunID, row.Revision, name, task)
		if err != nil {
			t.Fatalf("%s %s: %v", name, task, err)
		}
		return reply
	}
	stage("build", result.TaskID)
	handin, err := service.Store.GetMarshalHandIn(ctx, result.RunID, result.TaskID, 1)
	if err != nil {
		t.Fatal(err)
	}
	if len(handin.Value.ConformanceFindings) != 0 {
		t.Fatalf("Manual drift reached the hand-in a review turn reads: %v", handin.Value.ConformanceFindings)
	}
	reply := stage("review", result.TaskID)
	if strings.Contains(reply, "without a declared dependency") {
		t.Fatalf("Manual drift reached the chat: %s", reply)
	}
	if run, err := service.Snapshot(ctx, result.RunID); err != nil || run.Tasks[taskIndex(run, result.TaskID)].State != marshal.Accepted {
		t.Fatalf("Manual review returned the task for drift: %+v %v", run.Tasks, err)
	}
	stage("merge", result.TaskID)
	stage("close", "")
	run, err := service.Snapshot(ctx, result.RunID)
	if err != nil || run.State != marshal.Closed {
		t.Fatalf("Manual drift stopped the run: %+v %v", run.State, err)
	}
	snapshot, err := r.ArchitectureWorkspace(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if snapshot.Drift == nil || snapshot.Drift.State != architectureworkspace.DriftDrifted || snapshot.Drift.ManualFindings == 0 {
		t.Fatalf("Manual drift is not flagged: %+v", snapshot.Drift)
	}
	flagged := false
	for _, findings := range snapshot.Findings {
		for _, f := range findings {
			for _, p := range f.Provenance {
				flagged = flagged || p.Reviewer != "" && strings.HasPrefix(p.Delivery, architectureManualDrift+"-")
			}
		}
	}
	if !flagged {
		t.Fatalf("the reviewer's mismatch is not recorded as Manual drift: %+v", snapshot.Findings)
	}
}

// reviewStub installs a codex stub whose review gives verdict, the
// architecture verdict and the architecture mismatches.
func reviewStub(t *testing.T, verdict, architecture string, mismatches []string) {
	t.Helper()
	dir := t.TempDir()
	review, err := json.Marshal(map[string]any{"ArchitectureVerdict": architecture, "ArchitectureMismatches": mismatches, "Verdict": verdict, "Reviewer": "stub", "Reasons": []string{"the order criterion holds"}, "EvidenceRefs": []string{"diff"}})
	if err != nil {
		t.Fatal(err)
	}
	line, err := json.Marshal(map[string]any{"type": "item.completed", "item": map[string]string{"type": "agent_message", "text": string(review)}})
	if err != nil {
		t.Fatal(err)
	}
	script := fmt.Sprintf(fixtureProbes+"cat >/dev/null\nprintf '%%s\\n' '{\"type\":\"thread.started\",\"thread_id\":\"stub-session\"}'\nprintf '%%s\\n' '%s'\n", line)
	if err := os.WriteFile(filepath.Join(dir, "codex"), []byte(script), 0o700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", dir+string(os.PathListSeparator)+"/usr/bin"+string(os.PathListSeparator)+"/bin")
}

// Auto publishes a staged merge across an architecture revision and checks
// the merged tree for drift at delivery.
func TestAutoMergePublishesDuringArchitectureRevision(t *testing.T) {
	r, s := reviewedFixture(t)
	s.lifecycleBoundary = func(kind, boundary string) error {
		if kind == "merge" && boundary == "worktree" {
			allowStoreToUseAPI(t, r, false, "forbid")
		}
		return nil
	}
	if err := s.Merge(t.Context(), "run-arch", "s1"); err != nil {
		t.Fatal(err)
	}
	run, _, err := s.load(t.Context(), "run-arch")
	if err != nil || run.Operation != nil || run.Tasks[taskIndex(run, "s1")].State != marshal.Merged {
		t.Fatalf("the advisory merge did not finish: %+v %v", run, err)
	}
	head := gitTest(t, s.Repository, "rev-parse", integrationBranch("run-arch", run))
	var stop *DeliveryStopError
	if _, err := s.architectureDeliveryGateEdition(t.Context(), run, head); !errors.As(err, &stop) {
		t.Fatalf("delivery did not recheck the latest architecture: %v", err)
	}
}

// Fault injection: an accepted architecture that cannot be read at delivery
// stops an Auto delivery with an error before the target moves, never a
// pass.
func TestCloseFailsClosedOnAnUnreadableArchitecture(t *testing.T) {
	r, s, main := closeFixture(t)
	corruptAcceptedArchitecture(t, r)
	err := deliverArchitectureRunAsOwner(t, r, s, "run-arch")
	if err == nil || !strings.Contains(err.Error(), "cannot be read") {
		t.Fatalf("delivery with an unreadable architecture: %v", err)
	}
	if got := gitTest(t, s.Repository, "rev-parse", "refs/heads/main"); got != main {
		t.Fatalf("main moved to %s", got)
	}
}

// compilableShopBase removes the fixture's api -> store import. Since v0.8.5
// Marshal builds every Go hand-in itself and never offers one that does not
// compile for merge; with api importing store, the hand-in in which store
// starts using api is an import cycle. The architecture still lists the
// api -> store dependency, so only the store -> api use is in question.
func compilableShopBase(t *testing.T, dir string) {
	t.Helper()
	writeRepoFile(t, dir, "internal/api/h.go", "package api\n\nvar Y = 1\n")
	gitTest(t, dir, "add", "internal/api/h.go")
	gitTest(t, dir, "commit", "-m", "api without the store import")
}

// deliverArchitectureRunAsOwner delivers an Auto run the way the owner does
// since v0.9.1: an ordinary close is refused, and the owner's answer on the
// exact Deliver card runs the delivery on the fixture's own runtime (whose
// accepted architecture the delivery gate reads).
func deliverArchitectureRunAsOwner(t *testing.T, r *Runtime, s *MarshalService, id string) error {
	t.Helper()
	if err := s.Close(t.Context(), id); !errors.Is(err, ErrOwnerDeliveryRequired) {
		t.Fatalf("ordinary close bypassed the owner's Deliver card: %v", err)
	}
	local, err := r.OpenLocalControl(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	ctx := local.Context(t.Context())
	return s.closeRun(ctx, id, func(marshal.Run) {
		card, confirmed := r.OwnerDeliveryStatus(id)
		if confirmed || card.RunID != id {
			return
		}
		if err := r.ConfirmOwnerDelivery(ctx, card, "test owner confirms delivery"); err != nil {
			t.Fatal(err)
		}
	}, true)
}

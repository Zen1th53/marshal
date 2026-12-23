//go:build !governed

package app

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/Zen1th53/marshal/internal/adapter"
	"github.com/Zen1th53/marshal/internal/archconform"
	"github.com/Zen1th53/marshal/internal/authz"
	"github.com/Zen1th53/marshal/internal/constitution"
	"github.com/Zen1th53/marshal/internal/execution"
	"github.com/Zen1th53/marshal/internal/marshal"
	"github.com/Zen1th53/marshal/internal/marshal/driver"
	"github.com/Zen1th53/marshal/internal/model"
	"github.com/Zen1th53/marshal/internal/store"
)

func acceptAutoArchitecture(t *testing.T, r *Runtime, launch, ref string) {
	t.Helper()
	ctx := t.Context()
	if _, _, err := r.store.RecordProjectContractInstruction(ctx, r.ProjectContractBinding(), "SESSION-required", launch, ref, store.BrowserAcceptanceInstruction, time.Now().UTC().Add(time.Second)); err != nil {
		t.Fatal(err)
	}
	if applied, err := r.ApplyOwnerAcceptedProjectContract(ctx); err != nil || !applied {
		t.Fatalf("owner acceptance applied=%t: %v", applied, err)
	}
}

// The first architecture can be accepted between the planner's read and its
// plan. The plan is then taken with the accepted contract; a changed project
// source is still refused.
func TestPlanWrittenBeforeTheFirstAcceptIsStillTaken(t *testing.T) {
	for _, moved := range []bool{false, true} {
		r, draft, profile := canonicalNativeBridgeFixture(t, true)
		ctx := t.Context()
		writeRepoFile(t, r.ProjectRoot(), "app.js", "export const app = 1;\n")
		gitTest(t, r.ProjectRoot(), "add", "app.js")
		gitTest(t, r.ProjectRoot(), "commit", "-m", "Initial source")
		if _, err := r.RegisterProjectStructureDraft(ctx); err != nil {
			t.Fatal(err)
		}
		if err := r.store.SaveHarnessProfile(ctx, profile); err != nil {
			t.Fatal(err)
		}
		owner, err := r.OpenLocalControl(ctx)
		if err != nil {
			t.Fatal(err)
		}
		s := r.Marshal()
		s.InstalledVersion = func(context.Context, string) string { return "fixture-1" }
		s.GovernedDrivers = map[string]driver.Driver{"codex": &countingDriver{extremeMockDriver: extremeMockDriver{mode: marshal.Governed}}}
		broker := &MCPService{runtime: r, store: r.store, LocalControl: owner}
		launch := MCPLaunch{ID: "early-accept", Owner: "owner", Provider: "codex", Session: "auto-session"}
		var read *NativePlanningLeaseRead
		if _, err := broker.ReadPlanning(ctx, launch, "SESSION-required", &read); err != nil {
			t.Fatal(err)
		}
		acceptAutoArchitecture(t, r, StructureLaunch, "browser:early-accept")
		if moved {
			gitTest(t, r.ProjectRoot(), "commit", "--allow-empty", "-m", "Another commit")
		}
		draft.Plan.ID, draft.Plan.Goal.GoalID, draft.Plan.Goal.Revision = "fixture", "GOAL-fixture", 1
		_, _, err = broker.PersistPlanningDraft(ctx, launch, "SESSION-required", &read, s, "early-run", draft, marshal.Budget{})
		if moved {
			if err == nil {
				t.Fatal("a plan for an older source was taken")
			}
			continue
		}
		if err != nil {
			t.Fatalf("plan refused after an early Accept: %v", err)
		}
		accepted, err := r.store.ReadAcceptedProjectContract(ctx, r.ProjectContractBinding())
		if err != nil {
			t.Fatal(err)
		}
		if snapshot, err := s.PlanApprovalSnapshot(ctx, "early-run"); err != nil || snapshot.ContractDigest != accepted.Digest {
			t.Fatalf("contract=%q want %q: %v", snapshot.ContractDigest, accepted.Digest, err)
		}
	}
}

// Marshal ended without a goodbye while Auto built before the first Accept. The
// architecture is offered again, unchanged, or delivery could never be allowed.
func TestAutoOffersTheLostArchitectureAgainDuringTheBuild(t *testing.T) {
	// The Board offers it, or delivery does when it comes first: then delivery
	// waits for the Accept and goes on after it.
	t.Run("the Board", func(t *testing.T) { offersTheLostArchitectureAgain(t, false) })
	t.Run("delivery", func(t *testing.T) { offersTheLostArchitectureAgain(t, true) })
}

func offersTheLostArchitectureAgain(t *testing.T, byDelivery bool) {
	t.Helper()
	r, draft, profile := canonicalNativeBridgeFixture(t, true)
	ctx := t.Context()
	writeRepoFile(t, r.ProjectRoot(), "app.js", "export const app = 1;\n")
	gitTest(t, r.ProjectRoot(), "add", "app.js")
	gitTest(t, r.ProjectRoot(), "commit", "-m", "Initial source")
	if _, err := r.RegisterProjectStructureDraft(ctx); err != nil {
		t.Fatal(err)
	}
	if err := r.store.SaveHarnessProfile(ctx, profile); err != nil {
		t.Fatal(err)
	}
	owner, err := r.OpenLocalControl(ctx)
	if err != nil {
		t.Fatal(err)
	}
	s := r.Marshal()
	s.InstalledVersion = func(context.Context, string) string { return "fixture-1" }
	s.GovernedDrivers = map[string]driver.Driver{"codex": &countingDriver{extremeMockDriver: extremeMockDriver{mode: marshal.Governed}}}
	broker := &MCPService{runtime: r, store: r.store, LocalControl: owner}
	launch := MCPLaunch{ID: "lost-review", Owner: "owner", Provider: "codex", Session: "auto-session"}
	var read *NativePlanningLeaseRead
	if _, err := broker.ReadPlanning(ctx, launch, "SESSION-required", &read); err != nil {
		t.Fatal(err)
	}
	draft.Plan.ID, draft.Plan.Goal.GoalID, draft.Plan.Goal.Revision = "fixture", "GOAL-fixture", 1
	if _, _, err := broker.PersistPlanningDraft(ctx, launch, "SESSION-required", &read, s, "lost-review", draft, marshal.Budget{}); err != nil {
		t.Fatal(err)
	}
	binding := r.ProjectContractBinding()
	snapshot, err := s.PlanApprovalSnapshot(ctx, "lost-review")
	if err != nil {
		t.Fatal(err)
	}
	run, err := s.ApproveImportedPlan(owner.Context(ctx), "lost-review", snapshot)
	if err != nil || !s.defersArchitecture(ctx, run) {
		t.Fatalf("the run does not build before the Accept: %v", err)
	}
	before, found, err := r.store.ReadPendingProjectContract(ctx, binding, "")
	if err != nil || !found {
		t.Fatalf("no architecture waits: %v", err)
	}
	if err := r.store.ExpireMCPLaunch(ctx, binding.StorageID, before.Launch); err != nil {
		t.Fatal(err)
	}
	if byDelivery {
		_, err := s.architectureDeliveryGateEdition(ctx, run, r.ArchitectureRevisionCommit(ctx))
		var wait *architectureDeliveryWait
		if !errors.As(err, &wait) || wait.revision != before.Revision {
			t.Fatalf("delivery does not wait for the Accept: %v", err)
		}
	} else if err := r.RecoverInterruptedReview(ctx, "SESSION-required"); err != nil {
		t.Fatal(err)
	}
	after, found, err := r.store.ReadPendingProjectContract(ctx, binding, "")
	if err != nil || !found || after.Digest != before.Digest || after.Revision != before.Revision {
		t.Fatalf("offered again: %+v found=%v, was %+v: %v", after, found, before, err)
	}
	acceptAutoArchitecture(t, r, StructureLaunch, "browser:lost-review")
}

func TestAutoImportsAndDispatchesWhileArchitectureAcceptanceIsPending(t *testing.T) {
	r, draft, profile := canonicalNativeBridgeFixture(t, true)
	ctx := t.Context()
	writeRepoFile(t, r.ProjectRoot(), "app.js", "export const app = 1;\n")
	gitTest(t, r.ProjectRoot(), "add", "app.js")
	gitTest(t, r.ProjectRoot(), "commit", "-m", "Initial source")
	if _, err := r.RegisterProjectStructureDraft(ctx); err != nil {
		t.Fatal(err)
	}
	if err := r.store.SaveHarnessProfile(ctx, profile); err != nil {
		t.Fatal(err)
	}
	owner, err := r.OpenLocalControl(ctx)
	if err != nil {
		t.Fatal(err)
	}
	owned := owner.Context(ctx)
	worker := &countingDriver{extremeMockDriver: extremeMockDriver{mode: marshal.Governed}}
	s := r.Marshal()
	s.GateState = func(context.Context, string, string) (constitution.RuntimeState, error) {
		return constitution.RuntimeState{SandboxAvailable: true, NetworkEnforced: true, AuthorizedActor: true, EvidencePresent: true, EvidenceFresh: true, HarnessGovernance: constitution.GovernanceVerified}, nil
	}
	s.InstalledVersion = func(context.Context, string) string { return "fixture-1" }
	s.GovernedDrivers = map[string]driver.Driver{"codex": worker}
	settings, err := s.Store.GetMarshalSettings(ctx, s.ProjectID)
	if err != nil {
		t.Fatal(err)
	}
	settings.Value.ReviewPolicy.CrossReview = marshal.CrossReviewOff
	if _, err := s.Store.SetMarshalSettings(ctx, s.ProjectID, settings.Value, settings.Revision); err != nil {
		t.Fatal(err)
	}
	s.GovernedCheck = fixtureCheckRunner
	s.RequireArchitectureAcceptance = func(context.Context) error {
		_, err := r.store.ReadAcceptedProjectContract(ctx, r.ProjectContractBinding())
		return err
	}
	broker := &MCPService{runtime: r, store: r.store, LocalControl: owner}
	launch := MCPLaunch{ID: "auto-planning", Owner: "owner", Provider: "codex", Session: "auto-session"}
	var read *NativePlanningLeaseRead
	readContext, err := broker.ReadPlanning(ctx, launch, "SESSION-required", &read)
	if err != nil || !read.Complete() || !strings.Contains(string(readContext), "Architecture acceptance is required at delivery") {
		t.Fatalf("provisional context=%s complete=%t: %v", readContext, read.Complete(), err)
	}
	draft.Plan.Tasks[0].Instructions, draft.Tasks[0].Instructions = "Approved owner instructions", "Approved owner instructions"
	// Published drafts carry this placeholder, which the import replaces.
	draft.Plan.ID, draft.Plan.Goal.GoalID, draft.Plan.Goal.Revision = "fixture", "GOAL-fixture", 1
	run, _, err := broker.PersistPlanningDraft(ctx, launch, "SESSION-required", &read, s, "auto-run", draft, marshal.Budget{})
	if err != nil || run.State != marshal.Drafting || read != nil {
		t.Fatalf("import state=%s: %v", run.State, err)
	}
	if _, _, err := broker.PersistPlanningDraft(ctx, launch, "SESSION-required", &read, s, "auto-run", draft, marshal.Budget{}); !errors.Is(err, ErrNoNativePlanningRead) {
		t.Fatalf("duplicate import reused the planning read: %v", err)
	}
	snapshot, err := s.PlanApprovalSnapshot(ctx, "auto-run")
	if err != nil || snapshot.ContractDigest != "" || snapshot.CanonicalScopeDigest == "" {
		t.Fatalf("snapshot=%+v: %v", snapshot, err)
	}
	changed := snapshot
	changed.PackDigest = "changed"
	if _, err := s.ApproveImportedPlan(owned, "auto-run", changed); err == nil {
		t.Fatal("changed snapshot approved")
	}
	if _, err := s.ApproveImportedPlan(ctx, "auto-run", snapshot); !errors.Is(err, authz.ErrDenied) {
		t.Fatalf("unowned approval: %v", err)
	}
	approved, err := s.ApproveImportedPlan(owned, "auto-run", snapshot)
	if err != nil || approved.State != marshal.Approved || !approved.Process05Bound {
		t.Fatalf("approval without a model state=%s: %v", approved.State, err)
	}
	if retry, err := s.ApproveImportedPlan(owned, "auto-run", snapshot); err != nil || retry.ApprovalScopeDigest != approved.ApprovalScopeDigest || retry.PlanVersion != approved.PlanVersion {
		t.Fatalf("duplicate import attempted another approval: %+v %v", retry, err)
	}
	changed = snapshot
	changed.RouteSummary += "changed"
	if _, err := s.ApproveImportedPlan(owned, "auto-run", changed); !errors.Is(err, model.ErrConflict) {
		t.Fatalf("changed snapshot reused approval: %v", err)
	}
	dispatch, err := s.Dispatch(owned, "auto-run", "fix", "Fix README.md")
	if err != nil || worker.launches != 1 || dispatch.Handle == nil {
		t.Fatalf("dispatch launches=%d: %v", worker.launches, err)
	}
	actual := executeAutoFixtureTask(t, owned, r, s, approved, &harnessContextAdapter{provider: "codex", provisional: true})
	ownedRun, err := r.Execution().GetRun(owned, actual.RunID)
	if err != nil {
		t.Fatal(err)
	}
	fallback := profile
	fallback.Harness = "opencode"
	fallback.ExpiresAt = fallback.ProbedAt.Add(time.Hour)
	if err := r.store.SaveHarnessProfile(ctx, fallback); err != nil {
		t.Fatal(err)
	}
	if err := r.validateApprovedFallbackProfile(owned, s, ownedRun, actual, fallback.Harness); err != nil {
		t.Fatalf("verified fallback waited for architecture: %v", err)
	}
	if err := r.validateApprovedFallbackProfile(owned, s, ownedRun, actual, "claude"); err == nil {
		t.Fatal("provisional approval allowed an unverified fallback")
	}
	// Both live review roles use this read-only turn path. Since v0.9.13
	// a reviewer runs only on a checked strong model.
	reviewStub(t, string(marshal.VerdictAccept), "", nil)
	strongFixtureProviders(t, r, r.Marshal(), "codex")
	cli := &MarshalCLI{Provider: "codex", Dir: r.ProjectRoot(), ProjectID: r.ProjectIdentity(), runtime: r}
	reviewCtx := s.architectureReviewContext(owned, approved)
	if review, err := cli.Review(reviewCtx, approved.Tasks[0], marshal.HandIn{}, marshal.ControlFree); err != nil || review.Verdict != marshal.VerdictAccept {
		t.Fatalf("review while architecture is pending: %+v %v", review, err)
	}
	if cli.requiredTurnPreparation == nil || cli.requiredTurnPreparation.receipt.Binding.Contract.ID != "" {
		t.Fatal("provisional review acquired accepted context evidence")
	}
	// Import the owned execution's result and drive the real merge and
	// close operations with a fixture review verdict.
	current, rev, err := s.load(ctx, "auto-run")
	if err != nil {
		t.Fatal(err)
	}
	handin := autoFixtureHandIn(approved, actual, nil)
	if _, err := r.store.SetMarshalHandIn(ctx, "auto-run", "fix", 1, handin); err != nil {
		t.Fatal(err)
	}
	if _, err := r.store.SetMarshalReview(ctx, "auto-run", "fix", 1, marshal.Review{Verdict: marshal.VerdictAccept, Reviewer: "fixture reviewer"}); err != nil {
		t.Fatal(err)
	}
	current.Tasks[0].ResultCommit = actual.ResultCommit
	current.State = marshal.Reviewing
	for i, state := range []marshal.TaskState{marshal.HandedIn, marshal.Accepted} {
		current.Tasks[0].State = state
		if err := s.save(ctx, "auto-run", current, rev+int64(i)); err != nil {
			t.Fatal(err)
		}
	}
	if err := s.Merge(owned, "auto-run", "fix"); err != nil {
		t.Fatal(err)
	}
	gitTest(t, r.ProjectRoot(), "switch", "--detach", approved.BaseCommit)
	if err := ownerCloseAuto(t, owned, r, s, "auto-run"); err == nil || !strings.Contains(err.Error(), "delivery awaits an accepted architecture revision") {
		t.Fatalf("delivery without Accept: %v", err)
	}
	if got := gitTest(t, r.ProjectRoot(), "rev-parse", approved.TargetRef); got != approved.BaseCommit {
		t.Fatalf("target moved before acceptance: %s", got)
	}
	acceptAutoArchitecture(t, r, StructureLaunch, "browser:auto-first")
	if err := ownerCloseAuto(t, owned, r, s, "auto-run"); err != nil {
		t.Fatalf("delivery after Accept: %v", err)
	}
	closed, err := s.Snapshot(ctx, "auto-run")
	if err != nil || closed.State != marshal.Closed || gitTest(t, r.ProjectRoot(), "rev-parse", approved.TargetRef) == approved.BaseCommit {
		t.Fatalf("target did not move after acceptance: %s %v", closed.State, err)
	}
}

func executeAutoFixtureTask(t *testing.T, ctx context.Context, r *Runtime, s *MarshalService, run marshal.Run, client *harnessContextAdapter) execution.TaskExecution {
	t.Helper()
	r.adapters = map[string]adapter.Adapter{"codex": client}
	if _, err := r.RegisterAgent(ctx, RegisterAgentRequest{Name: "architecture fixture worker", Role: model.RoleDeveloper, ModelProvider: "codex"}); err != nil {
		t.Fatal(err)
	}
	engine := r.Execution()
	ownedRun, err := engine.StartRun(ctx, "SESSION-required", s.CanonicalPlanProjectID())
	if err != nil {
		t.Fatal(err)
	}
	if err := engine.SetPreserveBranch(ctx, ownedRun.RunID, run.BaseCommit); err != nil {
		t.Fatal(err)
	}
	taskID := run.Tasks[0].PlanTaskID
	result, err := engine.ExecuteTaskBound(ctx, ownedRun.RunID, taskID, run.BaseCommit)
	if err == nil && result.State == execution.RunNeedsApproval {
		if err := engine.Approve(ctx, result.Tasks[taskID].ApprovalID, "owner-fixture", "reviewed exact task"); err != nil {
			t.Fatal(err)
		}
		result, err = engine.ExecuteTaskBound(ctx, ownedRun.RunID, taskID, run.BaseCommit)
	}
	actual := result.Tasks[taskID]
	if err != nil || actual.State != execution.TaskCompletedPendingVerify || client.runs != 1 {
		t.Fatalf("owned provider dispatch: %+v, calls=%d: %v", result, client.runs, err)
	}
	return actual
}

func autoFixtureHandIn(run marshal.Run, task execution.TaskExecution, files []string) marshal.HandIn {
	return marshal.HandIn{BaseCommit: run.BaseCommit, ResultCommit: task.ResultCommit, Worker: "codex", Provider: "codex", Mode: marshal.Governed, FilesTouched: files,
		RuntimeObserved: []marshal.CommandRecord{{Command: "process05 " + task.RunID, Output: "imported " + task.ResultCommit}}}
}

func TestAutoIntegratesArchitectureDriftAndOffersWebRevision(t *testing.T) {
	r, draft, profile := canonicalNativeBridgeFixture(t, true)
	ctx := t.Context()
	dir := r.ProjectRoot()
	writeRepoFile(t, dir, "go.mod", "module example.com/auto\n\ngo 1.26\n")
	writeRepoFile(t, dir, "api/api.go", "package api\nvar Value = 1\n")
	writeRepoFile(t, dir, "store/store.go", "package store\nvar Value = 1\n")
	gitTest(t, dir, "add", "go.mod", "api", "store")
	gitTest(t, dir, "commit", "-m", "Initial modules")
	if _, err := r.RegisterProjectStructureDraft(ctx); err != nil {
		t.Fatal(err)
	}
	acceptAutoArchitecture(t, r, StructureLaunch, "browser:auto-baseline")
	accepted, err := r.store.ReadAcceptedProjectContract(ctx, r.ProjectContractBinding())
	if err != nil {
		t.Fatal(err)
	}
	if err := r.store.SaveHarnessProfile(ctx, profile); err != nil {
		t.Fatal(err)
	}
	owner, err := r.OpenLocalControl(ctx)
	if err != nil {
		t.Fatal(err)
	}
	owned := owner.Context(ctx)
	// A deterministic worker adds both an unowned file and a dependency.
	files := []string{"api/api.go", "extra/extra.go"}
	draft.Plan.Tasks[0].Paths, draft.Tasks[0].Files = files, files
	draft.Plan.Tasks[0].Instructions, draft.Tasks[0].Instructions = "Approved owner instructions", "Approved owner instructions"
	draft.Plan.ID, draft.Plan.Goal.GoalID, draft.Plan.Goal.Revision = "fixture", "GOAL-fixture", 1
	s := r.Marshal()
	s.GateState = func(context.Context, string, string) (constitution.RuntimeState, error) {
		return constitution.RuntimeState{SandboxAvailable: true, NetworkEnforced: true, AuthorizedActor: true, EvidencePresent: true, EvidenceFresh: true, HarnessGovernance: constitution.GovernanceVerified}, nil
	}
	s.InstalledVersion = func(context.Context, string) string { return "fixture-1" }
	s.GovernedDrivers = map[string]driver.Driver{"codex": &countingDriver{extremeMockDriver: extremeMockDriver{mode: marshal.Governed}}}
	s.GovernedCheck = fixtureCheckRunner
	settings, err := s.Store.GetMarshalSettings(ctx, s.ProjectID)
	if err != nil {
		t.Fatal(err)
	}
	settings.Value.ReviewPolicy.CrossReview = marshal.CrossReviewOff
	if _, err := s.Store.SetMarshalSettings(ctx, s.ProjectID, settings.Value, settings.Revision); err != nil {
		t.Fatal(err)
	}
	broker := &MCPService{runtime: r, store: r.store, LocalControl: owner}
	launch := MCPLaunch{ID: "auto-merged-planning", Owner: "owner", Provider: "codex", Session: "auto-session"}
	var read *NativePlanningLeaseRead
	if _, err := broker.ReadPlanning(ctx, launch, "SESSION-required", &read); err != nil {
		t.Fatal(err)
	}
	imported, _, err := broker.PersistPlanningDraft(ctx, launch, "SESSION-required", &read, s, "auto-integrated", draft, marshal.Budget{})
	if err != nil {
		t.Fatal(err)
	}
	snapshot, err := s.PlanApprovalSnapshot(ctx, "auto-integrated")
	if err != nil {
		t.Fatal(err)
	}
	run, err := s.ApproveImportedPlan(owned, "auto-integrated", snapshot)
	if err != nil {
		t.Fatal(err)
	}
	task := run.Tasks[0]
	actual := executeAutoFixtureTask(t, owned, r, s, run, &harnessContextAdapter{provider: "codex", purpose: accepted.Contract.Purpose, change: func(worktree string) error {
		if err := os.MkdirAll(filepath.Join(worktree, "extra"), 0755); err != nil {
			return err
		}
		if err := os.WriteFile(filepath.Join(worktree, "api/api.go"), []byte("package api\nimport \"example.com/auto/store\"\nvar Value = store.Value\n"), 0644); err != nil {
			return err
		}
		return os.WriteFile(filepath.Join(worktree, "extra/extra.go"), []byte("package extra\nvar Value = 2\n"), 0644)
	}})
	task.ResultCommit = actual.ResultCommit
	gitTest(t, dir, "switch", "--detach", imported.BaseCommit)
	h := autoFixtureHandIn(run, actual, files)
	outcome, err := s.architectureHandInForRun(ctx, run, task, h)
	if err != nil || outcome.Policy != marshal.ConformanceWarn || len(outcome.Findings) != 2 {
		t.Fatalf("advisory hand-in=%+v: %v", outcome, err)
	}
	architecture, required := s.reviewArchitecture(ctx, run, task)
	review := marshal.Review{Verdict: marshal.VerdictAccept, ArchitectureMismatches: []string{"api/api.go:store"}}
	if architecture == "" || required || checkArchitectureReview(&review, required) != nil || review.Verdict != marshal.VerdictAccept {
		t.Fatalf("review=%+v required=%t", review, required)
	}
	if _, err := r.store.SetMarshalHandIn(ctx, "auto-integrated", task.PlanTaskID, 1, h); err != nil {
		t.Fatal(err)
	}
	if _, err := r.store.SetMarshalReview(ctx, "auto-integrated", task.PlanTaskID, 1, review); err != nil {
		t.Fatal(err)
	}
	// The worker result is fixture data. Move it through the normal
	// integration operation and verify the private ref it publishes.
	run.Tasks[0] = task
	stored, err := r.store.GetMarshalRun(ctx, r.ProjectID(), "auto-integrated")
	if err != nil {
		t.Fatal(err)
	}
	run.State = marshal.Reviewing
	for i, state := range []marshal.TaskState{marshal.Dispatched, marshal.HandedIn, marshal.Accepted} {
		run.Tasks[0].State = state
		if err := s.save(ctx, "auto-integrated", run, stored.Revision+int64(i)); err != nil {
			t.Fatal(err)
		}
	}
	if err := s.Merge(owned, "auto-integrated", task.PlanTaskID); err != nil {
		t.Fatalf("integration refused: %v", err)
	}
	run, err = s.Snapshot(ctx, "auto-integrated")
	if err != nil || run.State != marshal.Verifying || run.Tasks[0].State != marshal.Merged {
		t.Fatalf("integration did not finish: %s %+v %v", run.State, run.Tasks, err)
	}
	head := gitTest(t, dir, "rev-parse", integrationBranch("auto-integrated", run))
	var stop *DeliveryStopError
	if err := ownerCloseAuto(t, owned, r, s, "auto-integrated"); !errors.As(err, &stop) || !strings.Contains(stop.Reason, "extra/extra.go") || !strings.Contains(stop.Reason, "uses part store") {
		t.Fatalf("drift did not stop delivery: %v", err)
	}
	web, err := r.ArchitectureWorkspace(ctx)
	if err != nil || web.Drift == nil || web.Drift.Revision == nil || web.Drift.Revision.Unowned != 1 || web.Drift.Revision.NewUses != 1 {
		data, _ := json.Marshal(web.Drift)
		t.Fatalf("Web revision offer %s: %v", data, err)
	}
	expected, err := r.ProjectGeneratedRevision(ctx, "", nil)
	if err != nil || len(expected.NewUses) != 1 {
		t.Fatalf("integrated revision preview=%+v: %v", expected, err)
	}
	revised, err := r.RegisterProjectGeneratedRevision(ctx, []archconform.Pair{expected.NewUses[0].Pair})
	if err != nil || !revised.Registered {
		t.Fatalf("integrated revision registration=%+v: %v", revised, err)
	}
	if err := ownerCloseAuto(t, owned, r, s, "auto-integrated"); !errors.As(err, &stop) {
		t.Fatalf("pending revision let delivery through: %v", err)
	}
	acceptAutoArchitecture(t, r, SyncLaunch, "browser:auto-revision")
	if err := ownerCloseAuto(t, owned, r, s, "auto-integrated"); err != nil {
		t.Fatalf("accepted integrated revision did not allow delivery: %v", err)
	}
	if got := gitTest(t, dir, "rev-parse", run.TargetRef); got != head {
		t.Fatalf("delivered %s instead of %s", got, head)
	}
	bound, err := r.ArchitectureAtCommit(ctx, head, "")
	if err != nil || !bound.Exact || len(bound.Bindings) == 0 || bound.Bindings[len(bound.Bindings)-1].Contract.Digest != revised.Digest {
		t.Fatalf("delivered architecture binding=%+v: %v", bound.Bindings, err)
	}
}

// ownerCloseAuto delivers an Auto run the way the owner does since v0.9.1:
// the close waits for the Deliver card and the owner answers it. A refusal
// before the card (an architecture gate, a drift stop) returns unchanged.
func ownerCloseAuto(t *testing.T, owned context.Context, r *Runtime, s *MarshalService, id string) error {
	t.Helper()
	if err := s.Close(owned, id); !errors.Is(err, ErrOwnerDeliveryRequired) {
		t.Fatalf("Auto close bypassed the owner's Deliver card: %v", err)
	}
	return s.closeRun(owned, id, func(marshal.Run) {
		card, confirmed := r.OwnerDeliveryStatus(id)
		if confirmed || card.RunID != id {
			return
		}
		if err := r.ConfirmOwnerDelivery(owned, card, "test owner confirms delivery"); err != nil {
			t.Error(err)
		}
	}, true)
}

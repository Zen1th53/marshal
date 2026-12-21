package app

import (
	"context"
	"github.com/Zen1th53/marshal/internal/statepath"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/Zen1th53/marshal/internal/marshal"
	"github.com/Zen1th53/marshal/internal/model"
	"github.com/Zen1th53/marshal/internal/project"
	"github.com/Zen1th53/marshal/internal/verification"
)

func TestMarshalWiredEveryTierHasIndependentRoles(t *testing.T) {
	// A single available provider must wire both independent roles for either tier.
	_, service := verifierProviderFixture(t, "claude")
	for _, tier := range []marshal.Tier{marshal.Standard, marshal.Ultra} {
		if err := service.requireIndependentVerifier(t.Context(), marshal.Run{Tier: tier}); err != nil {
			t.Fatal(err)
		}
	}
	if service.CrossReview == nil {
		t.Fatal("independent cross-review is not wired")
	}
	if service.IndependentVerify == nil {
		t.Fatal("independent verifier is not wired")
	}
}

func TestInstalledCLIVersionUsesClaudeBinaryForProcess05Harness(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	bin := t.TempDir()
	if err := os.WriteFile(filepath.Join(bin, "claude"), []byte("#!/bin/sh\nprintf 'claude-test 1.0\\n'\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
	if got := installedCLIVersion(t.Context(), "claude-code"); got != "claude-test 1.0" {
		t.Fatalf("claude-code harness version = %q", got)
	}
}

func TestInstalledCLIVersionRejectsNonProviderExecutable(t *testing.T) {
	if got := installedCLIVersion(t.Context(), "/usr/bin/git"); got != "" {
		t.Fatalf("non-provider version = %q", got)
	}
}

func TestMarshalWiredOffersOnlyRealProcess05Harnesses(t *testing.T) {
	fixture, _ := marshalFixture(t, 1)
	runtime := &Runtime{store: fixture.Store, layout: project.Layout{Root: fixture.Repository, Worktrees: fixture.Worktrees}}
	service, err := runtime.MarshalWired(MarshalWiring{Provider: "codex", Approver: func(context.Context, string, string) (string, error) { return "operator", nil }})
	if err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"codex", "claude-code", "opencode"} {
		if service.GovernedDrivers[name] == nil {
			t.Fatalf("real Process 05 harness %s is unavailable", name)
		}
	}
	if service.GovernedDrivers["antigravity"] != nil {
		t.Fatal("noncanonical antigravity worker alias was offered")
	}
	if got := service.GovernedDrivers["agy"] != nil; got != privateAGYEnabled() {
		t.Fatalf("AGY Process 05 driver wired=%t, private Linux enabled=%t", got, privateAGYEnabled())
	}
}

// wire replaces the fixture's gate state and verifier with the production
// ones, so the run is judged only by what the runtime observes. The fixture
// worker's harness is recorded as probed, with evidence, at the installed
// version, which is what makes it governed.
func wire(t *testing.T, s *MarshalService) {
	t.Helper()
	s.GateState = s.observedGateState
	s.Verify = s.verifyByChecks
	s.InstalledVersion = func(context.Context, string) string { return "1.0.0" }
	profile := model.HarnessProfile{Harness: "worker", InstalledVersion: "1.0.0", ProbeEvidenceID: "evidence-probe-1", ProbedAt: time.Now().UTC()}
	if err := s.Store.SaveHarnessProfile(context.Background(), profile); err != nil {
		t.Fatal(err)
	}
}

// A worker whose harness has no probe evidence is not launched: its work
// could not be accepted, so the task is escalated with the reason.
func TestM09UngovernedWorkerEscalatesBeforeDispatch(t *testing.T) {
	ctx := context.Background()
	s, repo := marshalFixture(t, 1)
	s.GateState = s.observedGateState
	s.Verify = s.verifyByChecks
	s.InstalledVersion = func(context.Context, string) string { return "1.0.0" }
	if _, err := s.StartPlanning(ctx, "run", "write files", marshal.Budget{}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Approve(ctx, "run"); err != nil {
		t.Fatal(err)
	}
	run, err := s.Execute(ctx, "run", marshalBrief, nil)
	if err != nil {
		t.Fatal(err)
	}
	if run.State != marshal.AwaitingUser || run.Tasks[0].State != marshal.Escalated {
		t.Fatalf("run %s task %s, want awaiting_user/escalated", run.State, run.Tasks[0].State)
	}
	if out := marshalGit(t, repo, "branch", "--list", statepath.RefName+"/run/a"); out != "" {
		t.Fatalf("an ungoverned worker was dispatched: %q", out)
	}
}

// A task the reviewer keeps returning moves to a different worker after the
// rework limit, and escalates when that worker fails too; the loop ends.
func TestM09ReassignMovesToAnotherWorkerThenEscalates(t *testing.T) {
	ctx := context.Background()
	s, _ := marshalFixture(t, 1)
	fake := s.Model.(marshalFakeModel)
	fake.review = marshal.Review{Verdict: marshal.VerdictReturn, Reviewer: "marshal", Reasons: []string{"not good enough"}}
	s.Model = fake
	// Both reviewers return it, so the rework limit applies rather than a
	// reviewer disagreement.
	setCrossReview(s, marshal.VerdictReturn, "not good enough")
	s.Drivers["other"] = s.Drivers["worker"]
	if _, err := s.StartPlanning(ctx, "run", "write files", marshal.Budget{}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Approve(ctx, "run"); err != nil {
		t.Fatal(err)
	}
	var workers []string
	run, err := s.Execute(ctx, "run", marshalBrief, func(r marshal.Run) { workers = append(workers, r.Tasks[0].Worker) })
	if err != nil {
		t.Fatal(err)
	}
	if run.State != marshal.AwaitingUser || run.Tasks[0].State != marshal.Escalated {
		t.Fatalf("run %s task %s, want awaiting_user/escalated", run.State, run.Tasks[0].State)
	}
	if run.Tasks[0].Worker != "other" {
		t.Fatalf("worker = %s; the task was never reassigned (saw %v)", run.Tasks[0].Worker, workers)
	}
}

// With the production gate state and check-based verification, a run whose
// work passes its approved checks at the integrated head closes.
func TestM09WiredRunClosesOnObservedState(t *testing.T) {
	ctx := context.Background()
	s, repo := marshalUserCloseFixture(t, 2)
	wire(t, s)
	if _, err := s.StartPlanning(ctx, "run", "write files", marshal.Budget{}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Approve(ctx, "run"); err != nil {
		t.Fatal(err)
	}
	run, err := executeToDelivery(t, s, ctx, "run", marshalBrief, nil)
	if err != nil {
		t.Fatal(err)
	}
	if run.State != marshal.Verifying {
		t.Fatalf("state = %s, want verifying", run.State)
	}
	marshalGit(t, repo, "checkout", "--detach")
	if err := deliverAsOwner(t, s, "run"); err != nil {
		t.Fatal(err)
	}
	if marshalGit(t, repo, "rev-parse", "refs/heads/main") != deliveredCommit(t, s, "run") {
		t.Fatal("target was not fast-forwarded")
	}
}

// Verification re-runs the approved checks at the integrated head; one that
// fails there makes the result incomplete.
func TestM09WiredVerificationFailsOnIntegratedCheck(t *testing.T) {
	ctx := context.Background()
	s, _ := marshalUserCloseFixture(t, 1)
	wire(t, s)
	if _, err := s.StartPlanning(ctx, "run", "write files", marshal.Budget{}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Approve(ctx, "run"); err != nil {
		t.Fatal(err)
	}
	run, err := executeToDelivery(t, s, ctx, "run", marshalBrief, nil)
	if err != nil || run.State != marshal.Verifying {
		t.Fatalf("execute: %s %v", run.State, err)
	}
	head := marshalGit(t, filepath.Join(s.Worktrees, "TASK-run-integration"), "rev-parse", "HEAD")
	session, binding, err := s.verifyByChecks(ctx, run, head)
	if err != nil || verification.Evaluate(session, binding, s.clock()) != verification.VerifiedComplete {
		t.Fatalf("passing checks: %v %v", verification.Evaluate(session, binding, s.clock()), err)
	}
	run.Tasks[0].Checks = append(run.Tasks[0].Checks, marshal.Check{Command: "test -f never-created.txt", Criteria: []string{"never"}})
	session, binding, err = s.verifyByChecks(ctx, run, head)
	if err != nil {
		t.Fatal(err)
	}
	if got := verification.Evaluate(session, binding, s.clock()); got == verification.VerifiedComplete {
		t.Fatal("a failing integrated check must not verify complete")
	}
}

// A check that commits leaves a clean tree but moves HEAD; verification must
// fail rather than bind the passing result to a commit that is not the one
// being closed.
func TestM09WiredVerificationFailsWhenCheckMovesHead(t *testing.T) {
	ctx := context.Background()
	s, _ := marshalUserCloseFixture(t, 1)
	wire(t, s)
	if _, err := s.StartPlanning(ctx, "run", "write files", marshal.Budget{}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Approve(ctx, "run"); err != nil {
		t.Fatal(err)
	}
	run, err := executeToDelivery(t, s, ctx, "run", marshalBrief, nil)
	if err != nil || run.State != marshal.Verifying {
		t.Fatalf("execute: %s %v", run.State, err)
	}
	head := marshalGit(t, filepath.Join(s.Worktrees, "TASK-run-integration"), "rev-parse", "HEAD")
	run.Tasks[0].Checks = append(run.Tasks[0].Checks, marshal.Check{Command: "git -c user.name=x -c user.email=x@example.invalid commit -q --allow-empty -m moved", Criteria: []string{"moves"}})
	session, binding, err := s.verifyByChecks(ctx, run, head)
	if err != nil {
		t.Fatal(err)
	}
	if verification.Evaluate(session, binding, s.clock()) == verification.VerifiedComplete {
		t.Fatal("a check that moved HEAD still verified complete")
	}
}

// A hand-in that adds a merge driver through .gitattributes is detected
// before any merge runs; a commented line does not count.
func TestM09DetectsMergeDriverInHandIn(t *testing.T) {
	_, repo := marshalFixture(t, 1)
	marshalGit(t, repo, "checkout", "-q", "-b", statepath.RefName+"/run/a")
	if err := os.WriteFile(filepath.Join(repo, ".gitattributes"), []byte("# * merge=ignored\n*.txt text\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	marshalGit(t, repo, "add", ".gitattributes")
	marshalGit(t, repo, "commit", "-q", "-m", "comment only")
	marshalGit(t, repo, "checkout", "-q", "main")
	sets, err := marshalSetsMergeDriverFrom(context.Background(), repo, "HEAD", statepath.RefName+"/run/a")
	if err != nil || sets {
		t.Fatalf("commented attribute: sets=%v err=%v", sets, err)
	}
	marshalGit(t, repo, "checkout", "-q", statepath.RefName+"/run/a")
	if err := os.WriteFile(filepath.Join(repo, ".gitattributes"), []byte("* merge=worker-driver\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	marshalGit(t, repo, "commit", "-q", "-am", "adds a merge driver")
	marshalGit(t, repo, "checkout", "-q", "main")
	sets, err = marshalSetsMergeDriverFrom(context.Background(), repo, "HEAD", statepath.RefName+"/run/a")
	if err != nil || !sets {
		t.Fatalf("merge driver attribute: sets=%v err=%v", sets, err)
	}
	// A folder name with non-ASCII bytes does not hide the file.
	marshalGit(t, repo, "checkout", "-q", "-b", statepath.RefName+"/run/b", "main")
	if err := os.MkdirAll(filepath.Join(repo, "d\u00f3c"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(repo, "d\u00f3c", ".gitattributes"), []byte("* merge=worker-driver\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	marshalGit(t, repo, "add", "d\u00f3c/.gitattributes")
	marshalGit(t, repo, "commit", "-q", "-m", "merge driver in a non-ASCII folder")
	marshalGit(t, repo, "checkout", "-q", "main")
	if sets, err = marshalSetsMergeDriverFrom(context.Background(), repo, "HEAD", statepath.RefName+"/run/b"); err != nil || !sets {
		t.Fatalf("merge driver in a non-ASCII folder: sets=%v err=%v", sets, err)
	}
}

// Before the user approves the plan, the runtime is not an authorized actor,
// and the state never claims control MARSHAL does not have.
func TestM09ObservedGateStateNeedsApproval(t *testing.T) {
	ctx := context.Background()
	s, _ := marshalFixture(t, 1)
	if _, err := s.StartPlanning(ctx, "run", "write files", marshal.Budget{}); err != nil {
		t.Fatal(err)
	}
	state, err := s.observedGateState(ctx, "run", "a")
	if err != nil {
		t.Fatal(err)
	}
	if state.AuthorizedActor {
		t.Fatal("an unapproved run must not make the runtime an authorized actor")
	}
	if state.HarnessGovernance.Governed() || state.HarnessGovernance == "" || state.SandboxAvailable || state.NetworkEnforced {
		t.Fatalf("state claims control MARSHAL does not have: %+v", state)
	}
	if _, err := s.Approve(ctx, "run"); err != nil {
		t.Fatal(err)
	}
	if state, err = s.observedGateState(ctx, "run", "a"); err != nil || !state.AuthorizedActor {
		t.Fatalf("approved run: %+v %v", state, err)
	}
}

func TestMarshalContentCheckPassesWorkerAndIntegrationMerge(t *testing.T) {
	s, _ := marshalUserCloseFixture(t, 1)
	wire(t, s)
	fake := s.Model.(marshalFakeModel)
	command := "test -f a.txt && test \"$(cat a.txt)\" = done"
	fake.draft.Tasks[0].Checks[0].Command = command
	fake.draft.Plan.Checks["a"][0] = command
	s.Model = fake
	if _, err := s.StartPlanning(t.Context(), "run", "write files", marshal.Budget{}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Approve(t.Context(), "run"); err != nil {
		t.Fatal(err)
	}
	run, err := executeToDelivery(t, s, t.Context(), "run", marshalBrief, nil)
	if err != nil || run.State != marshal.Verifying {
		t.Fatalf("execute: %s %v", run.State, err)
	}
	dir := filepath.Join(s.Worktrees, "TASK-run-integration")
	head := marshalGit(t, dir, "rev-parse", "HEAD")
	if parents := strings.Fields(marshalGit(t, dir, "rev-list", "--parents", "-n", "1", head)); len(parents) != 3 {
		t.Fatalf("expected integration merge with two parents: %v", parents)
	}
	session, _, err := s.verifyByChecks(t.Context(), run, head)
	if err != nil || session.RequiredChecks["a#0"] != verification.StatusPass {
		t.Fatalf("content check at integration merge: %+v %v", session, err)
	}
}

func TestGovernedOpenCodeCountsForReassignment(t *testing.T) {
	fixture, _ := marshalFixture(t, 1)
	runtime := &Runtime{store: fixture.Store, layout: project.Layout{Root: fixture.Repository, Worktrees: fixture.Worktrees}}
	service, err := runtime.MarshalWired(MarshalWiring{Provider: "codex", Approver: func(context.Context, string, string) (string, error) { return "operator", nil }})
	if err != nil {
		t.Fatal(err)
	}
	delete(service.GovernedDrivers, "claude")
	delete(service.GovernedDrivers, "claude-code")
	// This fixture checks only the original Codex/OpenCode replacement pair.
	delete(service.GovernedDrivers, "agy")
	if got := service.otherWorkerFor(context.Background(), marshal.DefaultSettings(), "codex", marshal.Governed); got != "opencode" {
		t.Fatalf("governed replacement = %q, want opencode", got)
	}
	if got := service.otherWorkerFor(context.Background(), marshal.DefaultSettings(), "opencode", marshal.Governed); got != "codex" {
		t.Fatalf("governed replacement = %q, want codex", got)
	}
}

func TestStagedBuilderGateUsesProposedWorker(t *testing.T) {
	ctx := t.Context()
	s, _ := marshalFixture(t, 1)
	if _, err := s.StartPlanning(ctx, "run", "write files", marshal.Budget{}); err != nil {
		t.Fatal(err)
	}
	var checked string
	s.InstalledVersion = func(_ context.Context, worker string) string { checked = worker; return "" }
	state, err := s.observedGateState(context.WithValue(ctx, stagedBuilderKey{}, "new-worker"), "run", "a")
	if err != nil || checked != "new-worker" || state.AuthorizedActor {
		t.Fatalf("staged worker %q changed plan authority: %v %v", checked, state, err)
	}
	if _, err = s.observedGateState(ctx, "run", "a"); err != nil || checked == "new-worker" {
		t.Fatalf("staged worker leaked into subsequent decision: %v", err)
	}
}

func TestIntegratedSkippedCheckEvidence(t *testing.T) {
	ctx := t.Context()
	s, _ := marshalUserCloseFixture(t, 1)
	wire(t, s)
	if _, err := s.StartPlanning(ctx, "run", "write files", marshal.Budget{}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Approve(ctx, "run"); err != nil {
		t.Fatal(err)
	}
	run, err := executeToDelivery(t, s, ctx, "run", marshalBrief, nil)
	if err != nil || run.State != marshal.Verifying {
		t.Fatal(run.State, err)
	}
	head := marshalGit(t, filepath.Join(s.Worktrees, "TASK-run-integration"), "rev-parse", "HEAD")
	run.Tasks[0].Checks = []marshal.Check{{Command: "echo 'OK (skipped=1)'"}}
	session, binding, err := s.verifyByChecks(ctx, run, head)
	if err != nil || verification.Evaluate(session, binding, s.clock()) != verification.VerifiedComplete || session.RequiredChecks[run.Tasks[0].PlanTaskID+"#0"] != verification.StatusSkipped {
		t.Errorf("full verification: %v %v", session.RequiredChecks, err)
	}
	receipt, err := s.runChecksOnlyReceipt(ctx, "run", run, head, "owner-close")
	if err != nil || len(receipt.Observations) == 0 || receipt.Observations[0].Status != verification.StatusSkipped || receipt.Passed() || !receipt.DeliveryEligible() {
		t.Errorf("checks only: %+v %v", receipt.Observations, err)
	}
	run.FinalCheckSkipped = session.HasSkippedChecks()
	s.ownerDeliveries = &sync.Map{}
	pending, err := s.beginOwnerDelivery(ctx, "run", run, 1, "main", run.BaseCommit, head)
	if err != nil {
		t.Fatal(err)
	}
	if reason := pending.request.Reason; strings.Contains(reason, "passed") || !strings.Contains(reason, "not run") {
		t.Fatal(reason)
	}
	run.OwnerDeliveryException, run.FinalFixRound = head, marshal.FinalFixLimit
	run.Settings.WorkMode = marshal.WorkModeAuto
	pending, err = s.beginOwnerDelivery(ctx, "exception", run, 1, "main", run.BaseCommit, head)
	if err != nil {
		t.Fatal(err)
	}
	if reason := pending.request.Reason; !strings.Contains(reason, "Deliver anyway") || strings.Contains(reason, "passed") || !strings.Contains(reason, "not run") {
		t.Fatal(reason)
	}
}

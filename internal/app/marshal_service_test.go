package app

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"github.com/Zen1th53/marshal/internal/statepath"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/Zen1th53/marshal/internal/constitution"
	"github.com/Zen1th53/marshal/internal/events"
	"github.com/Zen1th53/marshal/internal/marshal"
	"github.com/Zen1th53/marshal/internal/marshal/driver"
	"github.com/Zen1th53/marshal/internal/model"
	"github.com/Zen1th53/marshal/internal/plan"
	"github.com/Zen1th53/marshal/internal/projectid"
	"github.com/Zen1th53/marshal/internal/store"
	"github.com/Zen1th53/marshal/internal/verification"
)

type marshalFakeModel struct {
	draft  MarshalDraft
	review marshal.Review
	amend  MarshalDraft
}

func (m marshalFakeModel) Draft(context.Context, string) (MarshalDraft, error) { return m.draft, nil }
func (m marshalFakeModel) Review(_ context.Context, task marshal.Task, h marshal.HandIn, _ marshal.Control) (marshal.Review, error) {
	return reviewFixtureBlockers(m.review, task, h), nil
}

// Tests of downstream rework supply a failed criterion in the simulated verdict.
func reviewFixtureBlockers(review marshal.Review, task marshal.Task, h marshal.HandIn) marshal.Review {
	if review.Verdict != marshal.VerdictReturn || len(review.Blockers) > 0 || len(task.Criteria) == 0 {
		return review
	}
	reason := strings.Join(review.Reasons, "; ")
	if reason == "" {
		reason = "The hand-in failed the criterion."
	}
	review.Blockers = []marshal.ReviewBlocker{{
		Kind: "criterion", Subject: task.Criteria[0], Reason: reason, EvidenceRef: "result:" + h.ResultCommit,
	}}
	return review
}
func (m marshalFakeModel) Amend(context.Context, marshal.Run, string) (MarshalDraft, error) {
	return m.amend, nil
}

func marshalGit(t *testing.T, dir string, args ...string) string {
	t.Helper()
	cmd := exec.Command("git", append([]string{"-C", dir}, args...)...)
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("git %v: %v: %s", args, err, out)
	}
	return strings.TrimSpace(string(out))
}
func TestStartPlanningFromDraftUsesModelValidation(t *testing.T) {
	s, _ := marshalFixture(t, 1)
	draft := s.Model.(marshalFakeModel).draft
	run, err := s.StartPlanningFromDraft(t.Context(), "interactive", "goal", draft, marshal.Budget{})
	if err != nil || run.State != marshal.Drafting {
		t.Fatalf("valid draft: state=%s err=%v", run.State, err)
	}
	s2, _ := marshalFixture(t, 1)
	bad := s2.Model.(marshalFakeModel).draft
	bad.Tasks[0].Worker = ""
	if _, err := s2.StartPlanningFromDraft(t.Context(), "invalid", "goal", bad, marshal.Budget{}); err == nil {
		t.Fatal("invalid draft accepted")
	}
	if _, _, err := s2.load(t.Context(), "invalid"); err == nil {
		t.Fatal("invalid draft started a run")
	}
}

func TestMarshalDraftCannotReplaceApprovedScopeWithDuplicate(t *testing.T) {
	if sameStrings([]string{"a", "a"}, []string{"a", "b"}) {
		t.Fatal("duplicate entries masked a missing approved value")
	}
	if !sameStrings([]string{"b", "a", "a"}, []string{"a", "b", "a"}) {
		t.Fatal("equivalent scopes were rejected")
	}
}

func TestMarshalGovernedTaskDoesNotLaunchNativeDriver(t *testing.T) {
	ctx := context.Background()
	s, _ := marshalFixture(t, 1)
	s.Drivers["worker"] = driver.Codex("false")
	if _, err := s.StartPlanning(ctx, "run", "write", marshal.Budget{}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Approve(ctx, "run"); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Dispatch(ctx, "run", "a", "write"); err == nil || !strings.Contains(err.Error(), "task requires governed") {
		t.Fatalf("governed task was not refused before launch: %v", err)
	}
	run, _, err := s.load(ctx, "run")
	if err != nil || run.Tasks[0].State != marshal.Queued {
		t.Fatalf("failed dispatch changed task state: %+v %v", run.Tasks[0], err)
	}
}

func TestRuntimeOwnedGovernedDraftApprovalByEdition(t *testing.T) {
	s, _ := marshalFixture(t, 1)
	s.requireOwner = func() error { return nil }
	approvalCalls := 0
	s.ApprovalActor = func(context.Context, string, string) (string, error) {
		approvalCalls++
		return "operator", nil
	}
	started, err := s.StartPlanning(t.Context(), "run", "write file", marshal.Budget{})
	if err != nil {
		t.Fatal(err)
	}
	before, beforeRev, err := s.readRun(t.Context(), "run")
	if err != nil {
		t.Fatal(err)
	}
	if !s.requiresCanonicalGovernedApproval() {
		approved, err := s.Approve(t.Context(), "run")
		if err != nil || approved.State != marshal.Approved || approvalCalls == 0 {
			t.Fatalf("community governed draft approval: state=%s calls=%d err=%v", approved.State, approvalCalls, err)
		}
		return
	}
	if _, err := s.Approve(t.Context(), "run"); err == nil || !strings.Contains(err.Error(), "canonical approved Process 04 plan") {
		t.Fatalf("governed draft approval = %v, want Process 04 refusal", err)
	}
	after, afterRev, err := s.readRun(t.Context(), "run")
	if err != nil {
		t.Fatal(err)
	}
	if approvalCalls != 0 || beforeRev != afterRev || before.State != marshal.Drafting || after.State != marshal.Drafting || after.PlanID != started.PlanID || after.PlanVersion != 1 {
		t.Fatalf("refusal changed state or requested approval: calls=%d beforeRev=%d afterRev=%d before=%s after=%s plan=%s@%d", approvalCalls, beforeRev, afterRev, before.State, after.State, after.PlanID, after.PlanVersion)
	}
	p, err := s.Store.GetPlan(t.Context(), started.PlanID, 1)
	if err != nil || p.State != plan.StateReady {
		t.Fatalf("refusal changed plan state: %v %+v", err, p)
	}
}

func TestRuntimeOwnedNativeDraftStillApproves(t *testing.T) {
	s, _ := marshalFixture(t, 1)
	s.requireOwner = func() error { return nil }
	draft := s.Model.(marshalFakeModel).draft
	draft.Tasks[0].Mode = marshal.Native
	if _, err := s.StartPlanningFromDraft(t.Context(), "native", "write file", draft, marshal.Budget{}); err != nil {
		t.Fatal(err)
	}
	approved, err := s.Approve(t.Context(), "native")
	if err != nil || approved.State != marshal.Approved {
		t.Fatalf("native draft approval: state=%s err=%v", approved.State, err)
	}
}

func marshalFixture(t *testing.T, n int, databasePath ...string) (*MarshalService, string) {
	t.Helper()
	dbPath := filepath.Join(t.TempDir(), "state.db")
	if len(databasePath) > 0 {
		dbPath = databasePath[0]
	}
	return marshalFixtureAt(t, n, dbPath)
}

// marshalUserCloseFixture makes the two-stage acceptance policy explicit for
// tests that exercise verification and a later user close. Production defaults
// remain independently tested and standing authorization fixtures opt in.
func marshalUserCloseFixture(t *testing.T, n int, databasePath ...string) (*MarshalService, string) {
	t.Helper()
	s, repo := marshalFixture(t, n, databasePath...)
	settings, err := s.Store.GetMarshalSettings(t.Context(), s.ProjectID)
	if err != nil {
		t.Fatal(err)
	}
	settings.Value.AcceptanceMode = marshal.AcceptMarshalThenUser
	if _, err := s.Store.SetMarshalSettings(t.Context(), s.ProjectID, settings.Value, settings.Revision); err != nil {
		t.Fatal(err)
	}
	return s, repo
}

// resolvedTempDir is t.TempDir() with symlinks resolved. Production opens a
// project at its resolved root (project.Discover); on macOS the default TMPDIR
// is under /var, a symlink to /private/var.
func resolvedTempDir(t *testing.T) string {
	t.Helper()
	dir, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	return dir
}

func marshalFixtureAt(t *testing.T, n int, dbPath string) (*MarshalService, string) {
	t.Helper()
	ctx := context.Background()
	repo := resolvedTempDir(t)
	marshalGit(t, repo, "init", "-b", "main")
	marshalGit(t, repo, "config", "user.name", "Zen1th53")
	marshalGit(t, repo, "config", "user.email", "test@example.com")
	if err := os.WriteFile(filepath.Join(repo, "README.md"), []byte("base\n"), 0600); err != nil {
		t.Fatal(err)
	}
	marshalGit(t, repo, "add", "README.md")
	marshalGit(t, repo, "commit", "-m", "base")
	db, err := store.Open(ctx, dbPath)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	if err = db.Migrate(ctx); err != nil {
		t.Fatal(err)
	}
	const projectID = "PROJECT-0123456789abcdef0123456789abcdef"
	if err = db.InitProject(ctx, model.Project{ID: projectID, Repository: repo, DefaultBranch: "main", PackVersion: "test"}); err != nil {
		t.Fatal(err)
	}
	tasks := make([]plan.Task, n)
	mt := make([]marshal.Task, n)
	checks := map[string][]string{}
	for i := 0; i < n; i++ {
		id := string(rune('a' + i))
		file := id + ".txt"
		criterion := "file " + id + " exists"
		command := "test -f " + file
		tasks[i] = plan.Task{ID: id, Title: "write " + file, Criteria: []string{criterion}, Paths: []string{file}, Mutating: true, Weight: 1}
		mt[i] = marshal.Task{PlanTaskID: id, Worker: "worker", Mode: marshal.Governed, Checks: []marshal.Check{{Command: command, Criteria: []string{criterion}}}, Files: []string{file}, Criteria: []string{criterion}}
		checks[id] = []string{command}
		if i > 0 {
			tasks[i].DependsOn = []string{string(rune('a' + i - 1))}
			mt[i].DependsOn = append([]string(nil), tasks[i].DependsOn...)
		}
	}
	graph, err := plan.BuildGraph(tasks)
	if err != nil {
		t.Fatal(err)
	}
	p := plan.ExecutionPlan{ID: "PLAN-test", ProjectID: projectid.ID(projectID), Goal: plan.GoalBinding{GoalID: "GOAL-test", Revision: 1}, Version: 1, State: plan.StateReady, Mode: plan.ModeStandard, ConstitutionVersion: constitution.Current, Tasks: tasks, Checks: checks, Graph: graph}
	s := &MarshalService{Store: db, ProjectID: projectID, Repository: repo, Worktrees: filepath.Join(resolvedTempDir(t), "worktrees"), Reviewer: "marshal", Model: marshalFakeModel{draft: MarshalDraft{Plan: p, Tasks: mt}, review: marshal.Review{Verdict: marshal.VerdictAccept, Reviewer: "marshal"}}}

	// Fixture roles mirror production wiring for every tier; role-availability
	// tests explicitly remove them.
	s.ModelProvider = "model"
	s.CrossReview = func(_ context.Context, _ marshal.Task, h marshal.HandIn, _ marshal.Control) (marshal.Review, string, error) {
		return marshal.Review{ArchitectureVerdict: "conforms", Verdict: marshal.VerdictAccept, Reviewer: "cross-review:other", FreshSession: true, SessionID: "independent-review", EvidenceRefs: []string{"result:" + h.ResultCommit}}, "other", nil
	}
	s.VerifierProvider = func(context.Context, marshal.Run) (string, error) { return "verifier", nil }
	s.IndependentVerify = func(_ context.Context, run marshal.Run, head string, session verification.Session) (marshal.VerifierEvidence, error) {
		return marshal.VerifierEvidence{SessionID: "fresh-verifier-session", FreshSession: true, Reviewer: "verifier", Provider: "verifier", Commit: head, Verdict: "pass", InputDigest: verifierInputDigest(run, head, session)}, nil
	}
	s.GovernedCheck = fixtureCheckRunner
	s.ApprovalActor = func(context.Context, string, string) (string, error) { return "user", nil }
	s.GateState = func(context.Context, string, string) (constitution.RuntimeState, error) {
		return constitution.RuntimeState{SandboxAvailable: true, NetworkEnforced: true, AuthorizedActor: true, EvidencePresent: true, EvidenceFresh: true, HarnessGovernance: constitution.GovernanceVerified}, nil
	}
	s.Drivers = map[string]driver.Driver{"worker": driver.Governed{Provider: "test", Run: func(_ context.Context, req driver.Request) ([]marshal.CommandRecord, error) {
		file := filepath.Join(req.Worktree, req.Task.PlanTaskID+".txt")
		return nil, os.WriteFile(file, []byte("done\n"), 0600)
	}}}
	s.Verify = func(_ context.Context, run marshal.Run, head string) (verification.Session, verification.Binding, error) {
		b := verification.Binding{ProjectID: projectID, GoalID: "GOAL-test", PlanID: run.PlanID, RunID: "run", GoalRevision: 1, PlanVersion: run.PlanVersion, RunVersion: 1, TreeDigest: head, EnvironmentDigest: "test"}
		now := time.Now().UTC()
		return verification.Session{ID: "verification", Version: 1, Binding: b, RequiredChecks: map[string]verification.Status{"integration": verification.StatusPass}, CreatedAt: now, UpdatedAt: now}, b, nil
	}
	return s, repo
}
func knownCharge() marshal.Charge {
	return marshal.Charge{Tokens: marshal.Amount{Value: 1, Known: true}, Money: marshal.Amount{Value: 1, Known: true}, WallTime: time.Second}
}

func TestM09HappyPathTwoTasksVerifyClose(t *testing.T) {
	ctx := context.Background()
	s, repo := marshalFixture(t, 2)
	run, err := s.StartPlanning(ctx, "run", "write files", marshal.Budget{})
	if err != nil {
		t.Fatal(err)
	}
	if run.State != marshal.Drafting {
		t.Fatal(run.State)
	}
	run, err = s.Approve(ctx, "run")
	if err != nil {
		t.Fatal(err)
	}
	if run.State != marshal.Approved {
		t.Fatal(run.State)
	}
	for _, id := range []string{"a", "b"} {
		d, err := s.Dispatch(ctx, "run", id, "write file")
		if err != nil {
			t.Fatal(err)
		}
		if _, err = s.CollectHandIn(ctx, "run", d); err != nil {
			t.Fatal(err)
		}
		v, err := s.Review(ctx, "run", id, knownCharge())
		if err != nil || v != marshal.VerdictAccept {
			t.Fatalf("review %s: %s %v", id, v, err)
		}
		if err = s.Merge(ctx, "run", id); err != nil {
			t.Fatal(err)
		}
	}
	result, err := s.VerifyMerged(ctx, "run", knownCharge())
	if err != nil || result != verification.VerifiedComplete {
		t.Fatalf("verify: %s %v", result, err)
	}
	marshalGit(t, s.Repository, "checkout", "--detach")
	if err = s.Close(ctx, "run"); err != nil {
		t.Fatal(err)
	}
	got, _, err := s.load(ctx, "run")
	if err != nil || got.State != marshal.Closed {
		t.Fatalf("close: %+v %v", got, err)
	}
	target := marshalGit(t, repo, "rev-parse", "refs/heads/main")
	integrated := deliveredCommit(t, s, "run")
	if target != integrated {
		t.Fatal("target was not fast-forwarded")
	}
}

func TestM09ReturnTwiceReassignThenEscalate(t *testing.T) {
	ctx := context.Background()
	s, _ := marshalFixture(t, 1)
	if _, err := s.StartPlanning(ctx, "run", "write file", marshal.Budget{}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Approve(ctx, "run"); err != nil {
		t.Fatal(err)
	}
	draft := s.Model.(marshalFakeModel).draft
	s.Model = marshalFakeModel{draft: draft, review: marshal.Review{Verdict: marshal.VerdictReturn, Reviewer: "marshal"}}
	// Both reviewers return it, so the rework limit applies rather than a
	// reviewer disagreement.
	setCrossReview(s, marshal.VerdictReturn, "not done")
	for attempt := 0; attempt < 2; attempt++ {
		d, err := s.Dispatch(ctx, "run", "a", "write")
		if err != nil {
			t.Fatal(err)
		}
		if _, err = s.CollectHandIn(ctx, "run", d); err != nil {
			t.Fatal(err)
		}
		v, err := s.Review(ctx, "run", "a", knownCharge())
		if err != nil {
			t.Fatal(err)
		}
		want := marshal.VerdictReturn
		if attempt == 1 {
			want = marshal.VerdictReassign
		}
		if v != want {
			t.Fatalf("attempt %d: %s", attempt, v)
		}
	}
	s.Drivers["other"] = driver.Governed{Provider: "other", Run: func(_ context.Context, req driver.Request) ([]marshal.CommandRecord, error) {
		return nil, os.WriteFile(filepath.Join(req.Worktree, "a.txt"), []byte("rework\n"), 0600)
	}}
	if err := s.Reassign(ctx, "run", "a", "other"); err != nil {
		t.Fatal(err)
	}
	d, err := s.Dispatch(ctx, "run", "a", "rework")
	if err != nil {
		t.Fatal(err)
	}
	if _, err = s.CollectHandIn(ctx, "run", d); err != nil {
		t.Fatal(err)
	}
	v, err := s.Review(ctx, "run", "a", knownCharge())
	if err != nil || v != marshal.VerdictEscalate {
		t.Fatalf("result %s %v", v, err)
	}
	run, _, err := s.load(ctx, "run")
	if err != nil || run.State != marshal.AwaitingUser || run.Tasks[0].State != marshal.Escalated {
		t.Fatalf("state %+v %v", run, err)
	}
}

func TestEscalatedTaskRetryReassignCancel(t *testing.T) {
	ctx := context.Background()
	s, _ := marshalFixture(t, 2)
	s.Drivers["third"] = driver.Governed{Provider: "third", Run: func(_ context.Context, req driver.Request) ([]marshal.CommandRecord, error) {
		return nil, nil
	}}
	if _, err := s.StartPlanning(ctx, "run", "write file", marshal.Budget{}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Approve(ctx, "run"); err != nil {
		t.Fatal(err)
	}

	// 1. Escalate task "a" with rework limit reason
	if err := s.Escalate(ctx, "run", "a", marshal.CodeEscalated, "worker rework limit reached"); err != nil {
		t.Fatal(err)
	}

	// 2. Retry task "a"
	if err := s.RetryTask(ctx, "run", "a", false); err != nil {
		t.Fatalf("retry failed: %v", err)
	}
	run, _, err := s.load(ctx, "run")
	if err != nil || run.Tasks[0].State != marshal.Returned || run.State != marshal.Dispatching {
		t.Fatalf("unexpected state after retry: %+v", run)
	}

	// 3. Reassign task "a" from escalated state
	if err := s.Escalate(ctx, "run", "a", marshal.CodeEscalated, "worker rework limit reached"); err != nil {
		t.Fatal(err)
	}
	if err := s.Reassign(ctx, "run", "a", "third"); err != nil {
		t.Fatalf("reassign from escalated failed: %v", err)
	}
	run, _, err = s.load(ctx, "run")
	if err != nil || run.Tasks[0].State != marshal.Reassigned || run.Tasks[0].Worker != "third" {
		t.Fatalf("unexpected state after reassign: %+v", run)
	}

	// 4. Cancel task "a" from escalated state
	if err := s.Escalate(ctx, "run", "a", marshal.CodeEscalated, "no worker available"); err != nil {
		t.Fatal(err)
	}
	if err := s.CancelTask(ctx, "run", "a"); err != nil {
		t.Fatalf("cancel failed: %v", err)
	}
	run, _, err = s.load(ctx, "run")
	if err != nil || run.Tasks[0].State != marshal.Cancelled {
		t.Fatalf("unexpected state after cancel: %+v", run)
	}
	// Cancelling approved scope pauses even while another task is queued.
	if run.State != marshal.AwaitingUser || run.Pause == nil || run.Pause.ResumeState != "" {
		t.Fatalf("cancelled scope must await review: %+v", run)
	}
	// Cancelling every task still requires reviewed scope; it is not success.
	if err := s.Escalate(ctx, "run", "b", marshal.CodeEscalated, "not needed"); err != nil {
		t.Fatal(err)
	}
	if err := s.CancelTask(ctx, "run", "b"); err != nil {
		t.Fatal(err)
	}
	run, _, err = s.load(ctx, "run")
	if err != nil || run.State != marshal.AwaitingUser || run.Pause == nil || run.Pause.ResumeState != "" {
		t.Fatalf("cancelled scope must await reviewed amendment: %+v %v", run, err)
	}

	// 5. Permanent escalation reasons cannot be cleared by retry, reassign, or cancel
	sPerm, _ := marshalFixture(t, 1)
	if _, err := sPerm.StartPlanning(ctx, "run-perm", "write file", marshal.Budget{}); err != nil {
		t.Fatal(err)
	}
	if _, err := sPerm.Approve(ctx, "run-perm"); err != nil {
		t.Fatal(err)
	}
	for _, reason := range []string{"plan budget exceeded", "security: honeypot touched", "quarantine active", "suspension enforced"} {
		if err := sPerm.Escalate(ctx, "run-perm", "a", marshal.CodeEscalated, reason); err != nil {
			t.Fatal(err)
		}
		if err := sPerm.RetryTask(ctx, "run-perm", "a", false); err == nil {
			t.Fatalf("expected RetryTask to fail for reason %q", reason)
		}
		if err := sPerm.Reassign(ctx, "run-perm", "a", "other"); err == nil {
			t.Fatalf("expected Reassign to fail for reason %q", reason)
		}
		if err := sPerm.CancelTask(ctx, "run-perm", "a"); err == nil {
			t.Fatalf("expected CancelTask to fail for reason %q", reason)
		}
	}
}

func TestReassignDistinctErrorReasons(t *testing.T) {
	ctx := context.Background()
	s, _ := marshalFixture(t, 2)
	if _, err := s.StartPlanning(ctx, "run-err", "write file", marshal.Budget{}); err != nil {
		t.Fatal(err)
	}

	// 1. Missing task
	err := s.Reassign(ctx, "run-err", "nonexistent-task", "other")
	if err == nil || !strings.Contains(err.Error(), "task not found") {
		t.Fatalf("expected 'task not found', got %v", err)
	}

	// 2. Wrong state (task 'a' is Queued)
	err = s.Reassign(ctx, "run-err", "a", "other")
	if err == nil || !strings.Contains(err.Error(), "only escalated tasks can be reassigned") {
		t.Fatalf("expected 'only escalated tasks can be reassigned', got %v", err)
	}

	// Escalate task 'a'
	if err := s.Escalate(ctx, "run-err", "a", marshal.CodeEscalated, "temporary worker failure"); err != nil {
		t.Fatal(err)
	}

	// 3. Same harness (task 'a' has worker 'worker')
	run, _, err := s.load(ctx, "run-err")
	if err != nil {
		t.Fatal(err)
	}
	sameWorker := run.Tasks[0].Worker
	if isExtremeBuild {
		if err := s.ReassignByOperator(ctx, "run-err", "a", sameWorker, "retry current worker"); err == nil || !strings.Contains(err.Error(), marshal.SafetyPauseReason(marshal.CodeEscalated)) {
			t.Fatalf("active safety pause: %v", err)
		}
		s = governedEscalatedFixture(t)
		run, err = s.Snapshot(ctx, "run")
		if err != nil {
			t.Fatal(err)
		}
		err = s.ReassignByOperator(ctx, "run", "a", run.Tasks[0].Worker, "retry current worker")
	} else {
		err = s.ReassignByOperator(ctx, "run-err", "a", sameWorker, "retry current worker")
	}
	if err == nil || !strings.Contains(err.Error(), "cannot reassign to the same harness") {
		t.Fatalf("expected 'cannot reassign to the same harness', got %v", err)
	}
}

func TestSingleProviderFreshSessionRetryBounded(t *testing.T) {
	ctx := context.Background()
	s, _ := marshalFixture(t, 1)
	// Clear other drivers so only one worker exists
	for k := range s.Drivers {
		if k != "worker" {
			delete(s.Drivers, k)
		}
	}
	for k := range s.GovernedDrivers {
		if k != "worker" {
			delete(s.GovernedDrivers, k)
		}
	}
	if _, err := s.StartPlanning(ctx, "run", "write file", marshal.Budget{}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Approve(ctx, "run"); err != nil {
		t.Fatal(err)
	}
	if err := s.Escalate(ctx, "run", "a", marshal.CodeEscalated, "worker rework limit reached"); err != nil {
		t.Fatal(err)
	}

	// Retry without fresh-session flag fails for single provider
	if err := s.RetryTask(ctx, "run", "a", false); err == nil {
		t.Fatal("expected retry without fresh session to fail for single provider")
	}

	// Fresh session retry 1 succeeds
	if err := s.RetryTask(ctx, "run", "a", true); err != nil {
		t.Fatalf("fresh session retry 1 failed: %v", err)
	}
	run, _, err := s.load(ctx, "run")
	if err != nil || run.Tasks[0].FreshSessionRetries != 1 || run.Tasks[0].State != marshal.Returned {
		t.Fatalf("unexpected state after fresh session retry 1: %+v", run)
	}

	// Fresh session retry 2 succeeds
	if err := s.Escalate(ctx, "run", "a", marshal.CodeEscalated, "worker rework limit reached"); err != nil {
		t.Fatal(err)
	}
	if err := s.RetryTask(ctx, "run", "a", true); err != nil {
		t.Fatalf("fresh session retry 2 failed: %v", err)
	}
	run, _, err = s.load(ctx, "run")
	if err != nil || run.Tasks[0].FreshSessionRetries != 2 || run.Tasks[0].State != marshal.Returned {
		t.Fatalf("unexpected state after fresh session retry 2: %+v", run)
	}

	// Fresh session retry 3 fails (bound reached)
	if err := s.Escalate(ctx, "run", "a", marshal.CodeEscalated, "worker rework limit reached"); err != nil {
		t.Fatal(err)
	}
	err = s.RetryTask(ctx, "run", "a", true)
	if buildMaxFreshSessionRetries() == 0 {
		// Extreme sets no fresh-session retry bound.
		if err != nil {
			t.Fatalf("Marshal bounded fresh session retries: %v", err)
		}
		return
	}
	if err == nil {
		t.Fatal("expected fresh session retry to fail after reaching bounded limit")
	}
}

func TestReturnedTaskRetryPreservesReworkAndEscalatedRetry(t *testing.T) {
	ctx := context.Background()
	s, _ := marshalFixture(t, 1)
	if _, err := s.StartPlanning(ctx, "retry-returned", "write file", marshal.Budget{}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Approve(ctx, "retry-returned"); err != nil {
		t.Fatal(err)
	}
	run, rev, err := s.load(ctx, "retry-returned")
	if err != nil {
		t.Fatal(err)
	}
	if err := s.RetryTask(ctx, "retry-returned", "a", true); err == nil || !strings.Contains(err.Error(), "Choose Ctrl+K Continue or use the Web Continue button") {
		t.Fatalf("queued task needs actionable retry error: %v", err)
	}
	run, rev = advanceTaskFixture(t, s, "retry-returned", 0, marshal.Returned)
	run.Tasks[0].ReturnsByAgent = map[string]int{"worker": 1}
	run.Process05Bound, run.Process05Parallel = true, true
	if err := s.save(ctx, "retry-returned", run, rev); err != nil {
		t.Fatal(err)
	}
	if err := s.RetryTask(ctx, "retry-returned", "a", true); err != nil {
		t.Fatalf("returned task retry: %v", err)
	}
	run, _, err = s.load(ctx, "retry-returned")
	if err != nil || run.Tasks[0].State != marshal.Returned || run.Tasks[0].FreshSessionRetries != 1 || taskReturns(run.Tasks[0]) != 1 {
		t.Fatalf("returned retry lost its next attempt: %v %+v", err, run.Tasks[0])
	}
	if err := s.Escalate(ctx, "retry-returned", "a", marshal.CodeEscalated, "worker rework limit reached"); err != nil {
		t.Fatal(err)
	}
	if err := s.RetryTask(ctx, "retry-returned", "a", true); err != nil {
		t.Fatalf("escalated task retry: %v", err)
	}
	run, _, err = s.load(ctx, "retry-returned")
	wantReturns := 0
	if isExtremeBuild {
		wantReturns = 1
	}
	if err != nil || run.Tasks[0].State != marshal.Returned || run.Tasks[0].FreshSessionRetries != 2 || taskReturns(run.Tasks[0]) != wantReturns {
		t.Fatalf("escalated retry changed: %v %+v", err, run.Tasks[0])
	}
}

func TestM09MajorAmendmentPausesDispatch(t *testing.T) {
	ctx := context.Background()
	s, _ := marshalFixture(t, 1)
	if _, err := s.StartPlanning(ctx, "run", "write file", marshal.Budget{}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Approve(ctx, "run"); err != nil {
		t.Fatal(err)
	}
	original := s.Model.(marshalFakeModel).draft
	changed := original
	changed.Plan.Budget.MaxTasks = 2
	s.Model = marshalFakeModel{draft: original, amend: changed}
	run, err := s.Amend(ctx, "run", "increase budget")
	if err != nil {
		t.Fatal(err)
	}
	if run.State != marshal.Drafting {
		t.Fatal(run.State)
	}
	if _, err = s.Dispatch(ctx, "run", "a", "write"); err == nil {
		t.Fatal("dispatch continued during amendment")
	}
	if _, err = s.Approve(ctx, "run"); err != nil {
		t.Fatal(err)
	}
	if _, err = s.Dispatch(ctx, "run", "a", "write"); err != nil {
		t.Fatal(err)
	}
}

func TestMajorAmendmentProposalDoesNotMutateBeforeApproval(t *testing.T) {
	ctx := context.Background()
	s, _ := marshalFixture(t, 1)
	if _, err := s.StartPlanning(ctx, "run", "write file", marshal.Budget{}); err != nil {
		t.Fatal(err)
	}
	approved, err := s.Approve(ctx, "run")
	if err != nil {
		t.Fatal(err)
	}
	original := s.Model.(marshalFakeModel).draft
	changed := original
	changed.Plan.Budget.MaxTasks = 2
	s.Model = marshalFakeModel{draft: original, amend: changed}
	draft, major, err := s.ProposeAmend(ctx, "run", "increase budget")
	if err != nil || !major {
		t.Fatalf("proposal major=%v err=%v", major, err)
	}
	current, _, err := s.load(ctx, "run")
	if err != nil || current.PlanVersion != approved.PlanVersion || current.State != marshal.Approved {
		t.Fatalf("proposal changed the run: %+v %v", current, err)
	}
	if _, err := s.ApplyAmendDraftBound(ctx, "run", "increase budget", draft, approved.PlanVersion+1); err == nil {
		t.Fatal("stale proposal was applied")
	}
	current, err = s.ApplyAmendDraftBound(ctx, "run", "increase budget", draft, approved.PlanVersion)
	if err != nil || current.State != marshal.Drafting {
		t.Fatalf("approved proposal not staged for plan approval: %+v %v", current, err)
	}
}

func TestMarshalAmendmentRefusesExecutionModeChange(t *testing.T) {
	for _, mode := range []marshal.WorkerMode{marshal.Native, marshal.Governed} {
		for _, split := range []bool{false, true} {
			t.Run(string(mode)+fmt.Sprint(split), func(t *testing.T) {
				ctx := t.Context()
				s, _ := marshalFixture(t, 1)
				original := s.Model.(marshalFakeModel).draft
				original.Tasks[0].Mode = mode
				s.Model = marshalFakeModel{draft: original}
				if _, err := s.StartPlanning(ctx, "run", "write", marshal.Budget{}); err != nil {
					t.Fatal(err)
				}
				approved, err := s.Approve(ctx, "run")
				if err != nil {
					t.Fatal(err)
				}
				changed := original
				changed.Tasks = append([]marshal.Task(nil), original.Tasks...)
				changed.Plan.Routes = map[string]plan.Route{"a": {Provider: "test", Governance: constitution.GovernanceVerified}}
				changed.Tasks[0].Mode = marshal.Native
				if mode == marshal.Native {
					changed.Tasks[0].Mode = marshal.Governed
				}
				if split {
					changed.Tasks[0].PlanTaskID = "child"
					changed.Plan.Tasks = append([]plan.Task(nil), original.Plan.Tasks...)
					changed.Plan.Tasks[0].ID = "child"
					changed.Plan.Checks = map[string][]string{"child": original.Plan.Checks["a"]}
					changed.Plan.ParentTaskIDs = map[string]string{"child": "a"}
					changed.Plan.Routes = map[string]plan.Route{"child": {Provider: "test", Governance: constitution.GovernanceVerified}}
					changed.Plan.Assignments = plan.AssignmentPlan{Assignments: []plan.Assignment{{Tasks: []string{"child"}, Harness: "test"}}}
					changed.Plan.Graph, err = plan.BuildGraph(changed.Plan.Tasks)
					if err != nil {
						t.Fatal(err)
					}
				}
				currentPlan, err := s.Store.GetPlan(ctx, approved.PlanID, approved.PlanVersion)
				if err != nil {
					t.Fatal(err)
				}
				if _, err := currentPlan.AmendScoped(currentPlan.Version, "replace worker", changed.Plan); err != nil {
					t.Fatalf("plan amendment must preserve the other approved boundaries: %v", err)
				}
				s.Model = marshalFakeModel{draft: original, amend: changed}
				if _, _, err := s.ProposeAmend(ctx, "run", "change worker mode"); err == nil {
					t.Fatal("mode change proposal accepted")
				}
				if _, err := s.ApplyAmendDraftBound(ctx, "run", "change worker mode", changed, approved.PlanVersion); err == nil {
					t.Fatal("mode change applied with existing approval")
				}
				current, err := s.Snapshot(ctx, "run")
				if err != nil || current.PlanVersion != approved.PlanVersion || current.ApprovalScopeDigest != approved.ApprovalScopeDigest || current.Tasks[0].Mode != mode {
					t.Fatalf("refused amendment changed run: %+v err=%v", current, err)
				}
				changedRun := approved
				changedRun.Tasks = changed.Tasks
				if marshalApprovalDigest("plan", approved) == marshalApprovalDigest("plan", changedRun) {
					t.Fatal("approval digest does not bind worker mode")
				}
				changed.Tasks[0].Mode = mode
				s.Model = marshalFakeModel{amend: changed}
				if _, major, err := s.ProposeAmend(ctx, "run", "replace worker"); err != nil || major {
					t.Fatalf("amendment preserving mode refused: major=%v err=%v", major, err)
				}
			})
		}
	}
}

func TestM09MergeConflictReturnsAtIntegrationHead(t *testing.T) {
	ctx := context.Background()
	s, repo := marshalFixture(t, 2)
	draft := s.Model.(marshalFakeModel).draft
	// Independent tasks that change the same file: a dependent task starts
	// from the integration head and could not conflict with its dependency.
	for i := range draft.Tasks {
		draft.Tasks[i].Files = []string{"README.md"}
		draft.Tasks[i].Checks = []marshal.Check{{Command: "test -f README.md", Criteria: draft.Tasks[i].Criteria}}
		draft.Tasks[i].DependsOn = nil
		draft.Plan.Tasks[i].Paths = []string{"README.md"}
		draft.Plan.Tasks[i].DependsOn = nil
		draft.Plan.Checks[draft.Tasks[i].PlanTaskID] = []string{"test -f README.md"}
	}
	draft.Plan.Graph, _ = plan.BuildGraph(draft.Plan.Tasks)
	s.Model = marshalFakeModel{draft: draft, review: marshal.Review{Verdict: marshal.VerdictAccept, Reviewer: "marshal"}}
	s.Drivers["worker"] = driver.Governed{Provider: "test", Run: func(_ context.Context, req driver.Request) ([]marshal.CommandRecord, error) {
		return nil, os.WriteFile(filepath.Join(req.Worktree, "README.md"), []byte(req.Task.PlanTaskID+"\n"), 0600)
	}}
	if _, err := s.StartPlanning(ctx, "run", "write files", marshal.Budget{}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Approve(ctx, "run"); err != nil {
		t.Fatal(err)
	}
	// Both independent tasks start before either merges into integration so
	// launch admission sees the clean base, then merging a before b exercises
	// Merge's conflict return at the integration head.
	for _, id := range []string{"a", "b"} {
		d, err := s.Dispatch(ctx, "run", id, "write")
		if err != nil {
			t.Fatal(err)
		}
		if _, err = s.CollectHandIn(ctx, "run", d); err != nil {
			t.Fatal(err)
		}
		v, err := s.Review(ctx, "run", id, knownCharge())
		if err != nil || v != marshal.VerdictAccept {
			t.Fatalf("review: %s %v", v, err)
		}
	}
	for _, id := range []string{"a", "b"} {
		if err := s.Merge(ctx, "run", id); err != nil {
			t.Fatal(err)
		}
	}
	run, _, err := s.load(ctx, "run")
	if err != nil {
		t.Fatal(err)
	}
	head := marshalGit(t, repo, "rev-parse", "refs/heads/"+statepath.RefName+"/run/integration")
	if run.Tasks[1].State != marshal.Returned || run.Tasks[1].BaseCommit != head {
		t.Fatalf("conflict state %+v", run.Tasks[1])
	}
	if got := marshalGit(t, repo, "rev-parse", "refs/heads/"+statepath.RefName+"/run/b"); got == head {
		t.Fatal("conflicting task was rebased")
	}
}

func TestM09ResumeFromStore(t *testing.T) {
	ctx := context.Background()
	s, _ := marshalFixture(t, 1)
	if _, err := s.StartPlanning(ctx, "run", "write", marshal.Budget{}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Approve(ctx, "run"); err != nil {
		t.Fatal(err)
	}
	d, err := s.Dispatch(ctx, "run", "a", "write")
	if err != nil {
		t.Fatal(err)
	}
	if _, err = s.CollectHandIn(ctx, "run", d); err != nil {
		t.Fatal(err)
	}
	restarted := *s
	run, err := restarted.Resume(ctx, "run")
	if err != nil || run.Tasks[0].State != marshal.HandedIn {
		t.Fatalf("resume %+v %v", run, err)
	}
}

func TestM09PlanBudgetWallTimePausesRun(t *testing.T) {
	testM09PlanBudget(t, marshal.Budget{WallTime: marshal.Ceiling{Plan: 1}}, marshal.Charge{Tokens: marshal.Amount{Known: true}, Money: marshal.Amount{Known: true}, WallTime: 2 * time.Second})
}
func testM09PlanBudget(t *testing.T, budget marshal.Budget, charge marshal.Charge) {
	t.Helper()
	ctx := context.Background()
	s, _ := marshalFixture(t, 1)
	if _, err := s.StartPlanning(ctx, "run", "write", budget); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Approve(ctx, "run"); err != nil {
		t.Fatal(err)
	}
	d, err := s.Dispatch(ctx, "run", "a", "write")
	if err != nil {
		t.Fatal(err)
	}
	if _, err = s.CollectHandIn(ctx, "run", d); err != nil {
		t.Fatal(err)
	}
	if _, err = s.Review(ctx, "run", "a", charge); err != nil {
		t.Fatal(err)
	}
	run, _, err := s.load(ctx, "run")
	if err != nil || run.State != marshal.AwaitingUser {
		t.Fatalf("budget state %+v %v", run, err)
	}
}
func TestM09TaskBudgetReturnsAndRunContinues(t *testing.T) {
	ctx := context.Background()
	s, _ := marshalFixture(t, 1)
	if _, err := s.StartPlanning(ctx, "run", "write", marshal.Budget{WallTime: marshal.Ceiling{Task: 1}}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Approve(ctx, "run"); err != nil {
		t.Fatal(err)
	}
	d, err := s.Dispatch(ctx, "run", "a", "write")
	if err != nil {
		t.Fatal(err)
	}
	if _, err = s.CollectHandIn(ctx, "run", d); err != nil {
		t.Fatal(err)
	}
	v, err := s.Review(ctx, "run", "a", marshal.Charge{Tokens: marshal.Amount{Known: true}, Money: marshal.Amount{Known: true}, WallTime: 2 * time.Second})
	if err != nil || v != marshal.VerdictReturn {
		t.Fatalf("review %s %v", v, err)
	}
	run, _, _ := s.load(ctx, "run")
	if run.Tasks[0].State != marshal.Returned || run.State == marshal.AwaitingUser {
		t.Fatalf("state %+v", run)
	}
}
func TestM09NativeUnknownUsageDoesNotPause(t *testing.T) {
	ctx := context.Background()
	s, _ := marshalFixture(t, 1)
	// Both drivers use the same dispatch accounting. The governed fixture
	// exercises it without depending on the host's provider sandbox.
	if isExtremeBuild {
		model := s.Model.(marshalFakeModel)
		model.draft.Tasks[0].Mode = marshal.Native
		s.Model = model
		s.Drivers["worker"] = driver.Native{Provider: "fake", Binary: "sh", Args: func(driver.Request) []string { return []string{"-c", "printf done > a.txt"} }, Parse: func([]byte) []marshal.CommandRecord { return nil }}
	}
	if _, err := s.StartPlanning(ctx, "run", "write", marshal.Budget{}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Approve(ctx, "run"); err != nil {
		t.Fatal(err)
	}
	d, err := s.Dispatch(ctx, "run", "a", "write")
	if err != nil {
		t.Fatal(err)
	}
	if _, err = s.CollectHandIn(ctx, "run", d); err != nil {
		t.Fatal(err)
	}
	verdict, err := s.Review(ctx, "run", "a", marshal.Charge{Tokens: marshal.Amount{Known: true}, Money: marshal.Amount{Known: true}})
	if err != nil || verdict != marshal.VerdictAccept {
		t.Fatalf("unknown usage changed the verdict: %s %v", verdict, err)
	}
	run, err := s.Snapshot(ctx, "run")
	if err != nil || run.State == marshal.AwaitingUser || run.Tasks[0].State != marshal.Accepted {
		t.Fatalf("unknown usage blocked the task: %+v %v", run, err)
	}
	history, err := s.Store.MarshalDecisions(ctx, "run")
	if err != nil {
		t.Fatal(err)
	}
	found := false
	for _, event := range history {
		if event.Type == events.EventTypeMarshalUsageCharged && event.Data["charge_phase"] == "dispatch" && event.Data["usage_known"] == false {
			found = true
		}
	}
	if !found {
		t.Fatal("native unknown usage was not recorded")
	}
}

func TestM09CloseUsesProjectBranchOnDetachedHEAD(t *testing.T) {
	ctx := context.Background()
	s, repo := marshalFixture(t, 1)
	if _, err := s.StartPlanning(ctx, "run", "write", marshal.Budget{}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Approve(ctx, "run"); err != nil {
		t.Fatal(err)
	}
	d, err := s.Dispatch(ctx, "run", "a", "write")
	if err != nil {
		t.Fatal(err)
	}
	if _, err = s.CollectHandIn(ctx, "run", d); err != nil {
		t.Fatal(err)
	}
	if v, err := s.Review(ctx, "run", "a", knownCharge()); err != nil || v != marshal.VerdictAccept {
		t.Fatalf("review %s %v", v, err)
	}
	if err = s.Merge(ctx, "run", "a"); err != nil {
		t.Fatal(err)
	}
	if v, err := s.VerifyMerged(ctx, "run", knownCharge()); err != nil || v != verification.VerifiedComplete {
		t.Fatalf("verify %s %v", v, err)
	}
	marshalGit(t, repo, "checkout", "--detach")
	if err = deliverAsOwner(t, s, "run"); err != nil {
		t.Fatal(err)
	}
	if marshalGit(t, repo, "rev-parse", "refs/heads/main") != deliveredCommit(t, s, "run") {
		t.Fatal("default branch did not advance")
	}
}

func TestM09InvalidModelDraftNeverStartsRun(t *testing.T) {
	ctx := context.Background()
	s, _ := marshalFixture(t, 1)
	draft := s.Model.(marshalFakeModel).draft
	draft.Tasks[0].Checks[0].Command = "true"
	s.Model = marshalFakeModel{draft: draft}
	if _, err := s.StartPlanning(ctx, "run", "write", marshal.Budget{}); err == nil {
		t.Fatal("invalid model checks reached the store")
	}
	if _, _, err := s.load(ctx, "run"); err == nil {
		t.Fatal("invalid run was persisted")
	}
}

func TestM09StandingCloseAuthorization(t *testing.T) {
	ctx := context.Background()
	s, _ := marshalFixture(t, 1)
	settings := marshal.DefaultSettings()
	settings.AcceptanceMode = marshal.AcceptMarshal
	if _, err := s.Store.SetMarshalSettings(ctx, s.ProjectID, settings, 0); err != nil {
		t.Fatal(err)
	}
	if _, err := s.StartPlanning(ctx, "run", "write", marshal.Budget{}); err != nil {
		t.Fatal(err)
	}
	run, err := s.Approve(ctx, "run")
	if err != nil || !expectedCloseAuthority(run) {
		t.Fatalf("standing authorization %+v %v", run.CloseAuthorization, err)
	}
	s.ApprovalActor = nil
	d, err := s.Dispatch(ctx, "run", "a", "write")
	if err != nil {
		t.Fatal(err)
	}
	if _, err = s.CollectHandIn(ctx, "run", d); err != nil {
		t.Fatal(err)
	}
	if v, err := s.Review(ctx, "run", "a", knownCharge()); err != nil || v != marshal.VerdictAccept {
		t.Fatalf("review %s %v", v, err)
	}
	if err = s.Merge(ctx, "run", "a"); err != nil {
		t.Fatal(err)
	}
	if v, err := s.VerifyMerged(ctx, "run", knownCharge()); err != nil || v != verification.VerifiedComplete {
		t.Fatalf("verify %s %v", v, err)
	}
	marshalGit(t, s.Repository, "checkout", "--detach")
	if err = deliverAsOwner(t, s, "run"); err != nil {
		t.Fatal(err)
	}
}

func TestM09HeadlessModelOutputAndResumeID(t *testing.T) {
	cases := []struct{ provider, output, id string }{
		{"claude", `{"session_id":"claude-1","structured_output":{"Verdict":"accept","Reviewer":"marshal"}}`, "claude-1"},
		{"agy", `{"result":{"conversation_id":"agy-1","response":"{\"Verdict\":\"accept\",\"Reviewer\":\"marshal\"}"}}`, "agy-1"},
		{"codex", "{\"type\":\"thread.started\",\"thread_id\":\"codex-1\"}\n{\"type\":\"item.completed\",\"item\":{\"type\":\"agent_message\",\"text\":\"{\\\"Verdict\\\":\\\"accept\\\",\\\"Reviewer\\\":\\\"marshal\\\"}\"}}\n", "codex-1"},
	}
	for _, tc := range cases {
		t.Run(tc.provider, func(t *testing.T) {
			payload, id, err := marshalCLIOutput(tc.provider, []byte(tc.output))
			if err != nil || id != tc.id {
				t.Fatalf("output %s %v", id, err)
			}
			var review marshal.Review
			if err = json.Unmarshal(payload, &review); err != nil || review.Verdict != marshal.VerdictAccept {
				t.Fatalf("review %+v %v", review, err)
			}
		})
	}
}

func TestM09ResumeInterruptedCleanDispatch(t *testing.T) {
	ctx := context.Background()
	s, _ := marshalFixture(t, 1)
	s.Drivers["worker"] = driver.Governed{Provider: "test", Run: func(context.Context, driver.Request) ([]marshal.CommandRecord, error) { return nil, nil }}
	if _, err := s.StartPlanning(ctx, "run", "write", marshal.Budget{}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Approve(ctx, "run"); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Dispatch(ctx, "run", "a", "write"); err != nil {
		t.Fatal(err)
	}
	restarted := *s
	run, err := restarted.Resume(ctx, "run")
	if err != nil || run.Tasks[0].State != marshal.Returned {
		t.Fatalf("resume %+v %v", run, err)
	}
	restarted.Drivers["worker"] = driver.Governed{Provider: "test", Run: func(_ context.Context, req driver.Request) ([]marshal.CommandRecord, error) {
		return nil, os.WriteFile(filepath.Join(req.Worktree, "a.txt"), []byte("done"), 0600)
	}}
	if _, err = restarted.Dispatch(ctx, "run", "a", "retry"); err != nil {
		t.Fatal(err)
	}
}

func TestM09UltraDispatchRequiresCrossReviewAndVerifier(t *testing.T) {
	ctx := context.Background()
	s, _ := marshalFixture(t, 1)
	s.CrossReview = nil
	s.IndependentVerify = nil
	s.ModelProvider = "model"
	if _, err := s.StartPlanning(ctx, "run", "write", marshal.Budget{}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Approve(ctx, "run"); err != nil {
		t.Fatal(err)
	}
	d, err := s.Dispatch(ctx, "run", "a", "write")
	if err != nil {
		t.Fatal(err)
	}
	if _, err = s.CollectHandIn(ctx, "run", d); err != nil {
		t.Fatal(err)
	}
	if _, err = s.Review(ctx, "run", "a", knownCharge()); err == nil {
		t.Fatal("ULTRA review without cross-review passed")
	}
	if _, err := s.Resume(ctx, "run"); err != nil {
		t.Fatal(err)
	}
	s.CrossReview = func(context.Context, marshal.Task, marshal.HandIn, marshal.Control) (marshal.Review, string, error) {
		return marshal.Review{Verdict: marshal.VerdictAccept, Reviewer: "second", EvidenceRefs: []string{"check:test -f a.txt"}}, "other", nil
	}
	if v, err := s.Review(ctx, "run", "a", knownCharge()); err != nil || v != marshal.VerdictAccept {
		t.Fatalf("review %s %v", v, err)
	}
	if err = s.Merge(ctx, "run", "a"); err != nil {
		t.Fatal(err)
	}
	if _, err = s.VerifyMerged(ctx, "run", knownCharge()); err == nil {
		t.Fatal("ULTRA verified without independent verifier")
	}
	s.VerifierProvider = func(context.Context, marshal.Run) (string, error) { return "verifier", nil }
	s.IndependentVerify = func(_ context.Context, run marshal.Run, head string, session verification.Session) (marshal.VerifierEvidence, error) {
		if session.Binding.TreeDigest != head {
			return marshal.VerifierEvidence{}, errors.New("verifier saw a different commit")
		}
		return marshal.VerifierEvidence{SessionID: "fresh-verifier-session", FreshSession: true, Reviewer: "verifier", Provider: "verifier", Commit: head, Verdict: "pass", InputDigest: verifierInputDigest(run, head, session)}, nil
	}
	if v, err := s.VerifyMerged(ctx, "run", knownCharge()); err != nil || v != verification.VerifiedComplete {
		t.Fatalf("verify %s %v", v, err)
	}
}

func TestM09UltraRejectedCrossReviewReturnsTask(t *testing.T) {
	ctx := context.Background()
	s, _ := marshalFixture(t, 1)
	s.ModelProvider = "model"
	if _, err := s.StartPlanning(ctx, "run", "write", marshal.Budget{}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Approve(ctx, "run"); err != nil {
		t.Fatal(err)
	}
	d, err := s.Dispatch(ctx, "run", "a", "write")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.CollectHandIn(ctx, "run", d); err != nil {
		t.Fatal(err)
	}
	s.CrossReview = func(_ context.Context, task marshal.Task, h marshal.HandIn, _ marshal.Control) (marshal.Review, string, error) {
		review := marshal.Review{Verdict: marshal.VerdictReturn, Reviewer: "second", Reasons: []string{"implemented the wrong behavior"}, EvidenceRefs: []string{"check:test -f a.txt"}}
		return reviewFixtureBlockers(review, task, h), "other", nil
	}
	if verdict, err := s.Review(ctx, "run", "a", knownCharge()); err != nil || verdict != marshal.VerdictReturn {
		t.Fatalf("rejected cross-review: verdict=%s err=%v", verdict, err)
	}
	run, _, err := s.load(ctx, "run")
	if err != nil || run.Tasks[0].State != marshal.Returned || run.Tasks[0].ReturnsByAgent[run.Tasks[0].Worker] != 1 {
		t.Fatalf("task did not enter rework: run=%+v err=%v", run, err)
	}
	storedReview, err := s.Store.GetMarshalReview(ctx, "run", "a", 1)
	if err != nil || storedReview.Value.Independent == nil || storedReview.Value.Independent.Verdict != marshal.VerdictReturn || len(storedReview.Value.Independent.Reasons) != 1 {
		t.Fatalf("independent reasons were not retained with the review: %+v %v", storedReview.Value, err)
	}
	history, err := s.Store.MarshalDecisions(ctx, "run")
	if err != nil {
		t.Fatal(err)
	}
	found := false
	for _, event := range history {
		if event.Type == events.EventTypeMarshalTaskReturned && event.TaskID == "a" {
			found = event.Data["cross_review_verdict"] == string(marshal.VerdictReturn) && event.Data["cross_review_provider"] == "other" && event.Data["cross_review_same_provider_fallback"] == nil
		}
	}
	if !found {
		t.Fatal("cross-review rejection was not recorded with the task return")
	}
}

func TestUltraSameProviderCrossReviewRecordsFallback(t *testing.T) {
	ctx := context.Background()
	s, _ := marshalFixture(t, 1)
	s.ModelProvider = "model"
	if _, err := s.StartPlanning(ctx, "run", "write", marshal.Budget{}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Approve(ctx, "run"); err != nil {
		t.Fatal(err)
	}
	d, err := s.Dispatch(ctx, "run", "a", "write")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.CollectHandIn(ctx, "run", d); err != nil {
		t.Fatal(err)
	}
	s.CrossReview = func(_ context.Context, _ marshal.Task, h marshal.HandIn, _ marshal.Control) (marshal.Review, string, error) {
		return marshal.Review{SessionID: "fresh-review-session", FreshSession: true, Verdict: marshal.VerdictReturn, Reviewer: "second", Reasons: []string{"unrelated hypothetical caller"}, EvidenceRefs: []string{"check:test -f a.txt"}}, h.Worker, nil
	}
	if verdict, err := s.Review(ctx, "run", "a", knownCharge()); err != nil || verdict != marshal.VerdictAccept {
		t.Fatalf("review = %s, %v", verdict, err)
	}
	run, _, err := s.load(ctx, "run")
	if err != nil || taskReturns(run.Tasks[0]) != 0 {
		t.Fatalf("advice used the rework limit: %+v, %v", run.Tasks, err)
	}
	history, err := s.Store.MarshalDecisions(ctx, "run")
	if err != nil {
		t.Fatal(err)
	}
	found := false
	for _, event := range history {
		if event.Type == events.EventTypeMarshalTaskAccepted && event.TaskID == "a" {
			found = event.Data["cross_review_same_provider_fallback"] == true && slices.Contains(AcceptedReviewNotes(event), "unrelated hypothetical caller")
		}
	}
	if !found {
		t.Fatal("same-provider cross-review fallback was not recorded")
	}
}

// The service tests inject workers and checks. Keep executing their check
// fixtures and preserve all result/cleanliness assertions; production wiring
// supplies the observed sandbox instead.
func fixtureCheckRunner(ctx context.Context, _, _, _, dir, command string) marshal.CommandRecord {
	cmd := exec.CommandContext(ctx, "sh", "-c", command)
	cmd.Dir = dir
	out, err := cmd.CombinedOutput()
	code := 0
	if err != nil {
		code = -1
		if exit, ok := err.(*exec.ExitError); ok {
			code = exit.ExitCode()
		}
	}
	return marshal.CommandRecord{Command: command, ExitCode: code, Output: string(out)}
}

// An interrupted launch must preserve both its lifecycle receipt and the
// requirement for durable honeypot assurance when the process restarts.
func TestMarshalInterruptedLaunchPreservesHoneypotRequirement(t *testing.T) {
	dbPath := filepath.Join(t.TempDir(), "state.db")
	s, _ := marshalFixture(t, 1, dbPath)
	startIntegrityRun(t, s, marshal.Budget{})
	s.HandInGuard = func(context.Context, string, string, marshal.HandIn) (string, error) { return "scan", nil }
	interrupted := errors.New("interrupted launch")
	s.AfterLifecycleEffect = func(kind, id string) error {
		if kind == "launch" {
			return interrupted
		}
		return nil
	}
	if _, err := s.Dispatch(t.Context(), "run", "a", "write"); !errors.Is(err, interrupted) {
		t.Fatalf("launch fault: %v", err)
	}
	if err := s.Store.Close(); err != nil {
		t.Fatal(err)
	}
	db, err := store.Open(t.Context(), dbPath)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	restarted := *s
	restarted.Store = db
	restarted.HandInGuard = nil
	restarted.AfterLifecycleEffect = nil
	if err := restarted.RecoverPendingOperations(t.Context()); err != nil {
		t.Fatal(err)
	}
	run, _, err := restarted.load(t.Context(), "run")
	if err != nil {
		t.Fatal(err)
	}
	if run.Operation != nil || run.Tasks[0].State != marshal.Dispatched || !run.Tasks[0].HoneypotRequired {
		t.Fatalf("recovered launch lost integrity requirement: %+v", run)
	}
	if err := restarted.checkHoneypotAdmission(t.Context(), run.Tasks[0], run.BaseCommit); err == nil || !strings.Contains(err.Error(), "required clean scan missing") {
		t.Fatalf("recovered result admitted without scan: %v", err)
	}
}

func TestMarshalReplacementVerificationUsesRevisionTree(t *testing.T) {
	s := mergedRecoveryFixture(t)
	// A replacement changes merged task a; unchanged merged work is kept.
	draft := cloneMarshalDraft(s.Model.(marshalFakeModel).draft)
	draft.Plan.Budget.MaxTasks = 100
	draft.Tasks[0].Instructions = "write a.txt again"
	draft.Plan.Tasks[0].Instructions = draft.Tasks[0].Instructions
	run, err := s.ApplyAmendDraft(t.Context(), "run", "larger budget", draft)
	if err != nil {
		t.Fatal(err)
	}
	if run.ArtifactRevision == 0 {
		t.Fatal("replacement has no artifact revision")
	}
	if _, err := s.Approve(t.Context(), "run"); err != nil {
		t.Fatal(err)
	}
	dispatch, err := s.Dispatch(t.Context(), "run", "a", "write replacement")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.CollectHandIn(t.Context(), "run", dispatch); err != nil {
		t.Fatal(err)
	}
	if verdict, err := s.Review(t.Context(), "run", "a", knownCharge()); err != nil || verdict != marshal.VerdictAccept {
		t.Fatalf("replacement review: %s %v", verdict, err)
	}
	if err := s.Merge(t.Context(), "run", "a"); err != nil {
		t.Fatal(err)
	}
	run, _, err = s.load(t.Context(), "run")
	if err != nil {
		t.Fatal(err)
	}
	dir := filepath.Join(s.Worktrees, integrationTaskID("run", run))
	head := marshalGit(t, dir, "rev-parse", "HEAD")
	tree := marshalGit(t, dir, "rev-parse", "HEAD^{tree}")
	session, binding, err := s.verifyByChecks(t.Context(), run, head)
	if err != nil {
		t.Fatal(err)
	}
	if tree == head || binding.TreeDigest != tree || session.Binding.TreeDigest != tree {
		t.Fatalf("verification did not bind replacement tree: head=%s tree=%s binding=%+v", head, tree, binding)
	}
	if result := verification.Evaluate(session, binding, time.Now().UTC()); result != verification.VerifiedComplete {
		t.Fatalf("replacement checks: %s", result)
	}
}

func TestDraftWorkerSelectionCommitsWithRunAndPlan(t *testing.T) {
	s, _ := marshalFixture(t, 1)
	draft := s.Model.(marshalFakeModel).draft
	selection := &marshal.WorkerSelection{RequestedWorker: "codex", RequestedModel: "requested-model", SelectedModel: "verified-model", Reason: "Codex cooling: usage limit until reset"}
	draft.Tasks[0].WorkerSelection = selection
	if _, err := s.StartPlanningFromDraft(t.Context(), "selection", "goal", draft, marshal.Budget{}); err != nil {
		t.Fatal(err)
	}
	run, err := s.Snapshot(t.Context(), "selection")
	if err != nil || run.Tasks[0].WorkerSelection == nil || *run.Tasks[0].WorkerSelection != *selection {
		t.Fatalf("lost requested identity: %+v %v", run, err)
	}
	decisions, err := s.Store.MarshalDecisions(t.Context(), "selection")
	if err != nil || len(decisions) != 1 {
		t.Fatalf("selection history: %+v %v", decisions, err)
	}
	event := decisions[0]
	data, err := json.Marshal(event.Data)
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"worker-selection", "requested-model", "verified-model", selection.Reason, draft.Tasks[0].PlanTaskID, draft.Tasks[0].Worker} {
		if !strings.Contains(string(data), want) {
			t.Fatalf("selection missing %s: %s", want, data)
		}
	}
	if event.RunID != "selection" {
		t.Fatalf("uncorrelated selection: %+v", event)
	}
	// An optimistic-write conflict must not commit another routing decision.
	if _, err := s.StartPlanningFromDraft(t.Context(), "selection", "goal", draft, marshal.Budget{}); err == nil {
		t.Fatal("duplicate import succeeded")
	}
	after, err := s.Store.MarshalDecisions(t.Context(), "selection")
	if err != nil || len(after) != len(decisions) {
		t.Fatalf("failed import wrote selection: %+v %v", after, err)
	}
}

func TestDispatchDeliversApprovedModelToDriver(t *testing.T) {
	s, _ := marshalFixture(t, 1)
	draft := s.Model.(marshalFakeModel).draft
	draft.Plan.Routes = map[string]plan.Route{"a": {Provider: "worker", Model: "approved-exact-model"}}
	if _, err := s.StartPlanningFromDraft(t.Context(), "model", "write", draft, marshal.Budget{}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Approve(t.Context(), "model"); err != nil {
		t.Fatal(err)
	}
	observed := make(chan string, 1)
	s.Drivers["worker"] = driver.Governed{Provider: "worker", Run: func(_ context.Context, req driver.Request) ([]marshal.CommandRecord, error) {
		observed <- req.Model
		return nil, errors.New("fixture stops after observing admitted request")
	}}
	dispatch, err := s.Dispatch(t.Context(), "model", "a", "brief")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := dispatch.Driver.Wait(t.Context(), dispatch.Handle); err == nil {
		t.Fatal("fixture did not stop")
	}
	if got := <-observed; got != "approved-exact-model" {
		t.Fatalf("driver received model %q", got)
	}
}

// instructionsPresent enforces strict control per task: a strict task (or any
// task in a strict run) must carry instructions; a free task need not.
func TestInstructionsPresentPerTask(t *testing.T) {
	strictTask := marshal.Task{PlanTaskID: "a", Control: marshal.ControlStrict}
	strictWithInstr := marshal.Task{PlanTaskID: "a", Control: marshal.ControlStrict, Instructions: "do it"}
	freeTask := marshal.Task{PlanTaskID: "b", Control: marshal.ControlFree}
	plainTask := marshal.Task{PlanTaskID: "c"}

	freeRun := marshal.Run{Settings: marshal.Settings{Control: marshal.ControlFree}}
	strictRun := marshal.Run{Settings: marshal.Settings{Control: marshal.ControlStrict}}

	// A strict task without instructions is refused, naming the task.
	if err := instructionsPresent(freeRun, []marshal.Task{strictTask}); err == nil || !strings.Contains(err.Error(), "strict control needs instructions for task a") {
		t.Fatalf("strict task without instructions: %v", err)
	}
	// A strict task with instructions passes; a free task alongside it needs none.
	if err := instructionsPresent(freeRun, []marshal.Task{strictWithInstr, freeTask, plainTask}); err != nil {
		t.Fatalf("strict-with-instructions + free tasks refused: %v", err)
	}
	// A strict run makes every task strict: a free task without instructions is refused.
	if err := instructionsPresent(strictRun, []marshal.Task{freeTask}); err == nil || !strings.Contains(err.Error(), "strict control needs instructions for task b") {
		t.Fatalf("strict run free task: %v", err)
	}
}

// A closed run's work is merged and delivered: an amendment (here a major
// one, a cleanup with a new task) is refused before it is proposed or
// applied, so its merged task never goes back to the queue.
func TestAmendmentRefusedOnClosedRun(t *testing.T) {
	ctx := context.Background()
	s := mergedRecoveryFixture(t)
	if result, err := s.VerifyMerged(ctx, "run", knownCharge()); err != nil || result != verification.VerifiedComplete {
		t.Fatalf("verify: %s %v", result, err)
	}
	marshalGit(t, s.Repository, "checkout", "--detach")
	if err := s.Close(ctx, "run"); err != nil {
		t.Fatal(err)
	}
	closed, _, err := s.load(ctx, "run")
	if err != nil || closed.State != marshal.Closed || closed.Tasks[0].State != marshal.Merged {
		t.Fatalf("fixture not closed with a merged task: %+v %v", closed, err)
	}
	original := s.Model.(marshalFakeModel).draft
	changed := original
	changed.Plan.Budget.MaxTasks = 2
	s.Model = marshalFakeModel{draft: original, amend: changed}
	if _, _, err := s.ProposeAmend(ctx, "run", "remove cache files"); err == nil || !strings.Contains(err.Error(), "start a new goal") {
		t.Fatalf("a closed run took an amendment proposal: %v", err)
	}
	if _, err := s.ApplyAmendDraftBound(ctx, "run", "remove cache files", changed, closed.PlanVersion); err == nil {
		t.Fatal("a closed run applied an amendment")
	}
	after, _, err := s.load(ctx, "run")
	if err != nil || after.State != marshal.Closed || after.PlanVersion != closed.PlanVersion || after.Tasks[0].State != marshal.Merged {
		t.Fatalf("the refused amendment changed the closed run: %+v %v", after, err)
	}
}

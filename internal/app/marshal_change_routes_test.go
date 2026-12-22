package app

import (
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/Zen1th53/marshal/internal/events"
	"github.com/Zen1th53/marshal/internal/marshal"
	"github.com/Zen1th53/marshal/internal/plan"
)

// withGoal gives the fixture's plan the binding of a stored goal contract.
func withGoal(s *MarshalService, id string) MarshalDraft {
	fake := s.Model.(marshalFakeModel)
	d := cloneMarshalDraft(fake.draft)
	d.Plan.Goal = plan.GoalBinding{GoalID: id, Revision: 1, RequestDigest: "sha256:" + id}
	fake.draft = d
	s.Model = fake
	return d
}

// A plan published while a worker still runs is not taken and starts nothing
// beside the run. It is taken as soon as that work has ended.
func TestChangedPlanWaitsForWorkInProgress(t *testing.T) {
	ctx := t.Context()
	s, _ := marshalFixture(t, 1)
	draft := withGoal(s, "GOAL-one")
	if _, err := s.StartPlanning(ctx, "run", "write", marshal.Budget{}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Approve(ctx, "run"); err != nil {
		t.Fatal(err)
	}
	dispatch, err := s.Dispatch(ctx, "run", "a", "write")
	if err != nil {
		t.Fatal(err)
	}
	changed := addChangeTask(t, draft, "c")
	if target, err := s.PlanDraftTarget(ctx, "run", "GOAL-one", changed); err != nil || target != DraftWaits {
		t.Fatalf("target while a worker runs: %v %v", target, err)
	}
	before, rev, _ := s.load(ctx, "run")
	if _, err := s.StartPlanningFromDraft(ctx, "run", "write", changed, marshal.Budget{}); !errors.Is(err, ErrPlanChangeWaits) {
		t.Fatalf("the change was not held back: %v", err)
	}
	if after, now, _ := s.load(ctx, "run"); now != rev || after.PlanVersion != before.PlanVersion {
		t.Fatal("a waiting change altered the run")
	}
	if _, err := s.CollectHandIn(ctx, "run", dispatch); err != nil {
		t.Fatal(err)
	}
	if target, err := s.PlanDraftTarget(ctx, "run", "GOAL-one", changed); err != nil || target != DraftSameRun {
		t.Fatalf("target after the worker ended: %v %v", target, err)
	}
	run, err := s.StartPlanningFromDraft(ctx, "run", "write", changed, marshal.Budget{})
	if err != nil || run.State != marshal.Drafting || len(run.PlanReviewTasks()) != 2 {
		t.Fatalf("the change was not taken afterwards: %+v %v", run, err)
	}
}

// A safety decision is the owner's: a changed plan never answers it.
func TestChangedPlanDoesNotAnswerASafetyCard(t *testing.T) {
	ctx := t.Context()
	s := changeFixture(t)
	run, rev, err := s.load(ctx, "run")
	if err != nil {
		t.Fatal(err)
	}
	run.State = marshal.AwaitingUser
	run.Pause = &marshal.Pause{Code: marshal.CodeWallTime, Kind: marshal.SafetyDecisionKind, Reason: "limit", ResumeState: marshal.Verifying, Action: marshal.PauseResume}
	if !run.Pause.SafetyDecision() {
		t.Fatal("fixture pause is not a safety decision")
	}
	if err := s.save(ctx, "run", run, rev); err != nil {
		t.Fatal(err)
	}
	d := addChangeTask(t, s.Model.(marshalFakeModel).draft, "c")
	if _, err := s.StartPlanningFromDraft(ctx, "run", "write", d, marshal.Budget{}); err == nil || !strings.Contains(err.Error(), "safety card") {
		t.Fatalf("changed plan over a safety card: %v", err)
	}
	if after, _, _ := s.load(ctx, "run"); after.State != marshal.AwaitingUser || !after.Pause.SafetyDecision() {
		t.Fatalf("the safety card is gone: %+v", after)
	}
}

// Taking a change back before it is built returns the run to its delivery.
func TestRestoredPlanReturnsToDelivery(t *testing.T) {
	ctx := t.Context()
	s := changeFixture(t)
	draft := s.Model.(marshalFakeModel).draft
	for _, d := range []MarshalDraft{addChangeTask(t, draft, "c"), draft} {
		if _, err := s.StartPlanningFromDraft(ctx, "run", "write", d, marshal.Budget{}); err != nil {
			t.Fatal(err)
		}
	}
	run, err := s.Approve(ctx, "run")
	if err != nil || run.State != marshal.Verifying || run.Pause != nil || run.AmendmentPendingResume {
		t.Fatalf("the original plan did not return to delivery: %+v %v", run, err)
	}
	assertChangeDelivers(t, s, "a.txt")
}

// Another goal gets its own run. The replaced run closes truthfully, its
// merged work stays on its branch and the work mode unlocks.
func TestNewGoalClosesTheReplacedRun(t *testing.T) {
	ctx := t.Context()
	s, _ := marshalFixture(t, 1)
	draft := withGoal(s, "GOAL-one")
	if _, err := s.StartPlanning(ctx, "run", "write", marshal.Budget{}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Approve(ctx, "run"); err != nil {
		t.Fatal(err)
	}
	buildChange(t, s, "a")
	if target, err := s.PlanDraftTarget(ctx, "run", "GOAL-two", draft); err != nil || target != DraftNewRun {
		t.Fatalf("target of another goal's plan: %v %v", target, err)
	}
	changed := addChangeTask(t, draft, "c")
	if run, err := s.StartPlanningFromDraft(ctx, "run", "write", changed, marshal.Budget{}); err != nil || !run.AmendmentPendingResume {
		t.Fatalf("change of the first goal: %+v %v", run, err)
	}
	for goal, want := range map[string]DraftTarget{"GOAL-one": DraftSameRun, "GOAL-two": DraftNewRun, "": DraftSameRun} {
		if target, err := s.PlanDraftTarget(ctx, "run", goal, changed); err != nil || target != want {
			t.Fatalf("target for %q while the change waits: %v %v", goal, target, err)
		}
	}
	settings, err := s.Store.GetMarshalSettings(ctx, s.ProjectID)
	if err != nil {
		t.Fatal(err)
	}
	settings.Value.WorkMode = marshal.WorkModeManual
	if _, err := s.Store.SetMarshalSettings(ctx, s.ProjectID, settings.Value, settings.Revision); !errors.Is(err, marshal.ErrWorkModeLocked) {
		t.Fatalf("an open run must lock the work mode: %v", err)
	}
	closed, ended, err := s.CloseSupersededRun(ctx, "run", "run-two")
	if err != nil || !ended || !closed.Merged || closed.Integration == "" {
		t.Fatalf("replaced run: %+v %v %v", closed, ended, err)
	}
	if marshalGit(t, s.Repository, "show", closed.Integration+":a.txt") != "done" {
		t.Fatal("the merged work is not on the named branch")
	}
	run, _, err := s.load(ctx, "run")
	if err != nil || run.State != marshal.Closed || run.DeliveryKind != DeliveryNotDelivered || run.FinalCheckCommit != "" {
		t.Fatalf("replaced run is not truthfully closed: %+v %v", run, err)
	}
	if _, err := s.Store.SetMarshalSettings(ctx, s.ProjectID, settings.Value, settings.Revision); err != nil {
		t.Fatalf("the work mode stayed locked: %v", err)
	}
	if _, ended, err := s.CloseSupersededRun(ctx, "run", "run-two"); ended || err != nil {
		t.Fatalf("a closed run was closed again: %v %v", ended, err)
	}
}

// The owner can end a run whose changed plan is not approved. The plan nobody
// approved is cancelled with it, so it cannot be approved for a closed run.
func TestCloseWhileTheChangedPlanWaits(t *testing.T) {
	ctx := t.Context()
	s := changeFixture(t)
	before, _, _ := s.load(ctx, "run")
	d := addChangeTask(t, s.Model.(marshalFakeModel).draft, "c")
	pending, err := s.StartPlanningFromDraft(ctx, "run", "write", d, marshal.Budget{})
	if err != nil {
		t.Fatal(err)
	}
	closed, err := s.CloseUndeliveredDetail(ctx, "run")
	if err != nil || !closed.Merged {
		t.Fatalf("close: %+v %v", closed, err)
	}
	run, _, err := s.load(ctx, "run")
	if err != nil || run.State != marshal.Closed || run.PendingAmendment != nil || run.AmendmentPendingResume || run.PlanVersion != before.PlanVersion {
		t.Fatalf("closed run: %+v %v", run, err)
	}
	draft, err := s.Store.GetPlan(ctx, pending.PlanID, pending.PlanVersion)
	if err != nil {
		t.Fatal(err)
	}
	// Plan versions are never rewritten: the cancellation is the next one.
	p, err := s.Store.GetActivePlan(ctx, draft.ProjectID)
	if err != nil || p.ID != draft.ID || p.State != plan.StateCancelled {
		t.Fatalf("the unapproved plan survives its run: %s@%d %s %v", p.ID, p.Version, p.State, err)
	}
	if _, err := s.Approve(ctx, "run"); err == nil {
		t.Fatal("the changed plan of a closed run was approved")
	}
}

// The delivery records a passed final check on the exact delivered commit.
func TestDeliveryRecordsItsFinalCheck(t *testing.T) {
	ctx := t.Context()
	s := changeFixture(t)
	marshalGit(t, s.Repository, "checkout", "--detach")
	if err := deliverAsOwner(t, s, "run"); err != nil {
		t.Fatal(err)
	}
	run, _, err := s.load(ctx, "run")
	if err != nil || run.State != marshal.Closed || run.FinalCheckCommit != marshalGit(t, s.Repository, "rev-parse", "main") {
		t.Fatalf("the delivery does not carry its final check: %+v %v", run, err)
	}
	history, err := s.Store.MarshalDecisions(ctx, "run")
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range history {
		if e.Type == events.EventTypeMarshalRunClosed && e.Data["final_check"] == "passed" {
			return
		}
	}
	t.Fatal("the close event does not say that the final check passed")
}

// A command that holds the run for a moment does not cost the owner the
// changed plan: a draft can be saved only once per context read.
func TestChangedPlanWaitsOutAPassingCommand(t *testing.T) {
	s := changeFixture(t)
	d := addChangeTask(t, s.Model.(marshalFakeModel).draft, "c")
	w := s.runWriter("run")
	w.mu.Lock()
	go func() {
		time.Sleep(200 * time.Millisecond)
		w.mu.Unlock()
	}()
	run, err := s.StartPlanningFromDraft(t.Context(), "run", "write", d, marshal.Budget{})
	if err != nil || !run.AmendmentPendingResume {
		t.Fatalf("the change was lost to a passing command: %+v %v", run, err)
	}
}

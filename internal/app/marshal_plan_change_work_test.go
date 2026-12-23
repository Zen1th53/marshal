package app

import (
	"errors"
	"testing"

	"github.com/Zen1th53/marshal/internal/marshal"
)

// While an execution reviews or merges a task, a changed plan waits, and the run
// stays as it was. It is taken once that work is over.
func TestChangedPlanWaitsForReviewAndMerge(t *testing.T) {
	ctx := t.Context()
	s, _ := marshalFixture(t, 1)
	draft := withGoal(s, "GOAL-one")
	changed := addChangeTask(t, draft, "c")
	if _, err := s.StartPlanning(ctx, "run", "write", marshal.Budget{}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Approve(ctx, "run"); err != nil {
		t.Fatal(err)
	}
	executing := func(id string) {
		w := s.runWriter("run")
		w.stateMu.Lock()
		w.active, w.executionID = id != "", id
		w.stateMu.Unlock()
	}
	waits := func(when string) {
		t.Helper()
		before, rev, err := s.load(ctx, "run")
		if err != nil {
			t.Fatal(err)
		}
		if target, err := s.PlanDraftTarget(ctx, "run", "GOAL-one", changed); err != nil || target != DraftWaits {
			t.Errorf("%s the plan goes to %v, %v", when, target, err)
		}
		if err := s.planChangeBlocked("run", before); !errors.Is(err, ErrPlanChangeWaits) {
			t.Errorf("%s the plan is not held back: %v", when, err)
		}
		if after, now, _ := s.load(ctx, "run"); now != rev || after.PlanVersion != before.PlanVersion {
			t.Errorf("%s the waiting plan changed the run", when)
		}
	}

	d, err := s.Dispatch(ctx, "run", "a", "write")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.CollectHandIn(ctx, "run", d); err != nil {
		t.Fatal(err)
	}
	executing("execution")
	waits("under review")
	if _, err := s.Review(ctx, "run", "a", knownCharge()); err != nil {
		t.Fatal(err)
	}
	waits("accepted")
	executing("")
	merging := 0
	s.AfterLifecycleEffect = func(_, _ string) error {
		if merging++; merging == 1 {
			waits("while it is merged")
		}
		return nil
	}
	if err := s.Merge(ctx, "run", "a"); err != nil {
		t.Fatal(err)
	}
	s.AfterLifecycleEffect = nil
	if merging == 0 {
		t.Fatal("the merge was not seen")
	}
	run, err := s.StartPlanningFromDraft(ctx, "run", "write", changed, marshal.Budget{})
	if err != nil || run.State != marshal.Drafting || len(run.PlanReviewTasks()) != 2 {
		t.Fatalf("the plan was not taken afterwards: %+v %v", run, err)
	}
}

// The owner approves a changed plan for the whole run, so a task that had stopped
// for the owner is built with it, although nothing in that task changed.
func TestChangedPlanStartsAStoppedTaskAgain(t *testing.T) {
	ctx := t.Context()
	s, _ := marshalFixture(t, 2)
	if _, err := s.StartPlanning(ctx, "run", "write", marshal.Budget{}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Approve(ctx, "run"); err != nil {
		t.Fatal(err)
	}
	buildChange(t, s, "a")
	if err := s.Escalate(ctx, "run", "b", marshal.CodeBudget, "the budget of this task is used up"); err != nil {
		t.Fatal(err)
	}
	if run, _, err := s.load(ctx, "run"); err != nil || run.State != marshal.AwaitingUser || run.Tasks[1].State != marshal.Escalated {
		t.Fatalf("the task did not stop for the owner: %+v %v", run, err)
	}
	changed := addChangeTask(t, s.Model.(marshalFakeModel).draft, "c")
	if _, err := s.StartPlanningFromDraft(ctx, "run", "write", changed, marshal.Budget{}); err != nil {
		t.Fatal(err)
	}
	run, err := s.Approve(ctx, "run")
	if err != nil || run.Pause != nil || run.Tasks[0].State != marshal.Merged || run.Tasks[1].State != marshal.Queued {
		t.Fatalf("after the approval: %+v %v", run, err)
	}
	buildChange(t, s, "b")
	buildChange(t, s, "c")
}

package app

import (
	"testing"

	"github.com/Zen1th53/marshal/internal/app/control"
	"github.com/Zen1th53/marshal/internal/marshal"
)

func TestReworkHostReadsAmendedPlanAfterPause(t *testing.T) {
	h, s := executionHostFixture(t)
	ctx := t.Context()
	run, rev, err := s.load(ctx, "run")
	if err != nil {
		t.Fatal(err)
	}
	run.Settings.WorkMode = marshal.WorkModeAuto
	run.State = marshal.AwaitingUser
	run.Pause = &marshal.Pause{Code: marshal.CodeGovernedRework, TaskID: run.Tasks[0].PlanTaskID, Action: marshal.PauseUsePlan}
	run.Tasks[0].State = marshal.Reassigned
	h.mu.Lock()
	h.executions["run"] = &hostExecution{state: control.MarshalExecutionState{RunID: "run", Run: run}}
	h.mu.Unlock()
	if _, err := s.Store.SetMarshalRun(ctx, s.ProjectID, "run", run, rev); err != nil {
		t.Fatal(err)
	}
	draft := rewordFirstTask(s.Model.(marshalFakeModel).draft)
	next, err := s.StartPlanningFromDraft(ctx, "run", "write file", draft, marshal.Budget{})
	if err != nil {
		t.Fatal(err)
	}
	snap, err := h.Snapshot(ctx, control.MarshalExecution{ID: "run"})
	if err != nil {
		t.Fatal(err)
	}
	if got := snap.MarshalExecution.Run; got.PlanVersion != next.PlanVersion || got.PendingAmendment == nil || got.ReworkDropTask() == "" {
		t.Fatalf("host still shows %s version %d", got.State, got.PlanVersion)
	}
	reviewed, err := s.PlanApprovalSnapshot(ctx, "run")
	if err != nil {
		t.Fatal(err)
	}
	resumed, err := s.ApproveAndResumeAmendment(ctx, "run", reviewed)
	if err != nil || resumed.Pause != nil || resumed.State != marshal.Approved || resumed.Tasks[0].State != marshal.Queued {
		t.Fatalf("resume: %s %+v %v", resumed.State, resumed.Pause, err)
	}
}

//go:build linux && !governed

package tui

import (
	"fmt"
	"strings"
	"testing"

	"github.com/Zen1th53/marshal/internal/app"
	"github.com/Zen1th53/marshal/internal/constitution"
	"github.com/Zen1th53/marshal/internal/execution"
	"github.com/Zen1th53/marshal/internal/model"
	"github.com/Zen1th53/marshal/internal/plan"
	"github.com/Zen1th53/marshal/internal/projectid"
)

func pauseAllLaneWorkspace(t *testing.T) (*Workspace, []string) {
	t.Helper()
	w := startupCodexDecisionWorkspace(t)
	rt, ctx := w.runtime, t.Context()
	goal := model.GoalContract{ID: "GOAL-pause-lane", SessionID: w.sessionID, ProjectID: rt.ProjectIdentity(), Revision: 1, OriginalRequest: "bounded fixture", DesiredOutcome: "bounded fixture", Confirmation: model.ConfirmationApproved, ConstitutionVersion: constitution.Current.String(), Risk: model.R1, AuthoritySource: "fixture"}
	if err := rt.Store().SaveGoalContract(ctx, goal, 0); err != nil {
		t.Fatal(err)
	}
	e := rt.Execution().Engine()
	parent := execution.ExecutionRun{RunID: "parent-pause-lane", ProjectID: projectid.ID(rt.ProjectIdentity()), SessionID: w.sessionID, GoalID: goal.ID, GoalRevision: 1, PlanID: "PLAN-pause", PlanVersion: 1, Mode: plan.ModeUltra, Delivery: execution.DeliveryPreserveBranch, BaseCommit: "fixture-base", State: execution.RunReady, Tasks: map[string]execution.TaskExecution{}, Provenance: execution.RunProvenance{RepoRoot: rt.ProjectRoot()}}
	for i := range 3 {
		id := fmt.Sprintf("task-%d", i)
		parent.Tasks[id] = execution.TaskExecution{RunID: parent.RunID, TaskID: id, CanonicalTaskID: fmt.Sprintf("TASK-pause-%d", i), State: execution.TaskPending, AssignedHarness: "codex", AssignedModel: "fixture", TargetFiles: []string{fmt.Sprintf("marker-%d.txt", i)}}
	}
	if err := e.RunStore().CreateRun(ctx, parent); err != nil {
		t.Fatal(err)
	}
	var lanes []string
	for i := range 3 {
		lane, err := e.OpenTaskLane(ctx, parent.RunID, fmt.Sprintf("task-%d", i), parent.BaseCommit)
		if err != nil {
			t.Fatal(err)
		}
		lanes = append(lanes, lane.RunID)
		lane.State = execution.RunRunning
		if err := e.RunStore().UpdateRun(ctx, *lane); err != nil {
			t.Fatal(err)
		}
	}
	installRunControlSeam(t, w)
	return w, lanes
}

func TestStopAndContinueReleasesLanesForMarshalAdmission(t *testing.T) {
	w, lanes := pauseAllLaneWorkspace(t)
	ctx := t.Context()
	if _, err := w.ExecuteCommand(ctx, "/marshal stop"); err != nil {
		t.Fatal(err)
	}
	got := runStates(t, w, ctx)
	for _, lane := range lanes {
		if got[lane] != execution.RunPaused {
			t.Fatalf("Stop left lane %s in %s", lane, got[lane])
		}
	}

	old := runExecuting
	t.Cleanup(func() { runExecuting = old })
	runExecuting = func(_ *app.ExecutionService, id string) bool { return id == lanes[0] }
	if _, err := w.ExecuteCommand(ctx, "continue"); err == nil || !strings.Contains(err.Error(), "still stopping") {
		t.Fatalf("Continue while a worker is settling: %v", err)
	}
	runExecuting = old

	if _, err := w.ExecuteCommand(ctx, "/resume all"); err != nil {
		t.Fatal(err)
	}
	got = runStates(t, w, ctx)
	for _, lane := range lanes {
		if got[lane] != execution.RunReady {
			t.Fatalf("Continue left lane %s in %s, want READY for the Marshal", lane, got[lane])
		}
	}
}

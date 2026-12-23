package tui

import (
	"errors"
	"strings"
	"testing"

	"github.com/Zen1th53/marshal/internal/app"
	"github.com/Zen1th53/marshal/internal/app/control"
	"github.com/Zen1th53/marshal/internal/marshal"
	"github.com/Zen1th53/marshal/internal/model"
	"github.com/Zen1th53/marshal/internal/plan"
	"github.com/Zen1th53/marshal/internal/webboard"
)

// neighbourRun is a Manual run with two queued tasks, docs and site. change
// saves one of them anew, as its own work does.
func neighbourRun(t *testing.T, docs marshal.TaskState) (w *Workspace, change func(task string) int64) {
	t.Helper()
	w, rt := receiptTestWorkspace(t, "neighbour-tasks")
	t.Cleanup(w.Close)
	enableManualPlanningForTest(t, w)
	if _, err := w.manualPlanningCommand(t.Context(), "goal", "Document the interface", nil); err != nil {
		t.Fatal(err)
	}
	goal, err := w.manualGoal(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	p := plan.ExecutionPlan{ID: "PLAN-neighbours", ProjectID: rt.Marshal().CanonicalPlanProjectID(), Version: 1, State: plan.StateReady,
		Mode: plan.ModeStandard, Goal: plan.BindGoal(goal)}
	if err := w.store.SavePlan(t.Context(), p, 0); err != nil {
		t.Fatal(err)
	}
	p.Version, p.State = 2, plan.StateApproved
	p.Routes = map[string]plan.Route{"docs": {Provider: "codex"}, "site": {Provider: "codex"}}
	if err := w.store.SavePlan(t.Context(), p, 1); err != nil {
		t.Fatal(err)
	}
	run := marshal.Run{PlanID: p.ID, PlanVersion: p.Version, State: marshal.Approved, Settings: marshal.DefaultSettings(),
		Tasks: []marshal.Task{{PlanTaskID: "docs", Title: "Docs", State: docs}, {PlanTaskID: "site", Title: "Site", State: marshal.Queued}}}
	run.Settings.WorkMode = marshal.WorkModeManual
	seedMarshalRunForReceiptTest(t, w, "RUN-neighbours", run)
	return w, func(task string) int64 {
		t.Helper()
		record, err := w.store.GetMarshalRun(t.Context(), rt.ProjectID(), "RUN-neighbours")
		if err != nil {
			t.Fatal(err)
		}
		run := record.Value
		run.Tasks[manualTaskIndex(run, task)].Title += ", changed"
		rev, err := w.store.SetMarshalRun(t.Context(), rt.ProjectID(), "RUN-neighbours", run, record.Revision)
		if err != nil {
			t.Fatal(err)
		}
		return rev
	}
}

// A press on the page is for one task: it stands while another task of the run
// moves, and is refused when its own task did. The governed edition binds a press
// to the whole run.
func TestWebPressStandsWhileAnotherTaskMoves(t *testing.T) {
	for _, tc := range []struct {
		moved  string
		stands bool
	}{{"site", marshal.ManualSafeguardsOptional}, {"docs", false}} {
		w, change := neighbourRun(t, marshal.Queued)
		press := mustRunCapability(t, w, "manual/build")
		if press.TaskID != "docs" {
			t.Fatalf("the page offers %+v", press)
		}
		action := runTestAction(t, w, press, "press-"+tc.moved, webboard.SettingPayload{})
		if rev := change(tc.moved); rev == press.Revision {
			t.Fatal("the run did not move")
		}
		execute, refusal := w.webManualCommand(*action.Command, webboard.SettingPayload{})
		if (execute != nil) != tc.stands {
			t.Errorf("%s moved: taken %v, refused with %+v", tc.moved, execute != nil, refusal)
		}
		if !tc.stands && refusal.Status != "refused" {
			t.Errorf("%s moved: %+v", tc.moved, refusal)
		}
		webMessagesInFlight.Delete(action.Command.RequestID)
	}
}

// An order from another terminal reaches the host with the revision that terminal
// saw. With the digest of its task it stands while only a neighbour moved. A
// client that sends no digest is held to the whole run, as before.
func TestOrderFromAnotherTerminalIsBoundToItsTask(t *testing.T) {
	const moved, own = "a neighbour moved", "its own task moved"
	for _, stage := range []struct {
		name string
		docs marshal.TaskState // no worker or Git step starts from it
	}{{"build", marshal.Merged}, {"merge", marshal.Queued}, {"accept-unreviewed", marshal.Queued}, {"drop", marshal.Queued}} {
		for _, tc := range []struct {
			name     string
			digest   bool
			change   string
			conflict bool
		}{
			{moved, true, "site", !marshal.ManualSafeguardsOptional},
			{own, true, "docs", true},
			{moved + ", no digest", false, "site", true},
			{"nothing moved, no digest", false, "", false},
		} {
			t.Run(stage.name+"/"+tc.name, func(t *testing.T) {
				w, change := neighbourRun(t, stage.docs)
				record, err := w.store.GetMarshalRun(t.Context(), w.runtime.ProjectID(), "RUN-neighbours")
				if err != nil {
					t.Fatal(err)
				}
				op := control.ManualPlanning{Stage: stage.name, Text: "docs", Source: control.SourceBoard}
				if tc.digest {
					op.TaskDigest = app.TaskCommandDigest(record.Value.Tasks[0])
				}
				if tc.change != "" {
					change(tc.change)
				}
				result, err := w.hostManualPlanning(t.Context(), control.Command{RequestID: "order", IdempotencyKey: "order", ProjectID: w.runtime.ProjectIdentity(),
					SessionID: w.sessionID, TargetID: "RUN-neighbours", ExpectedRevision: record.Revision}, op)
				if got := errors.Is(err, model.ErrConflict); got != tc.conflict {
					t.Errorf("a conflict %v, want %v: %q, %v", got, tc.conflict, result.Text, err)
				}
				if tc.digest && tc.conflict && marshal.ManualSafeguardsOptional && !strings.Contains(err.Error(), "ask docs changed after you gave this order") {
					t.Errorf("the refusal says %q", err)
				}
				if after, err := w.store.GetMarshalRun(t.Context(), w.runtime.ProjectID(), "RUN-neighbours"); err != nil || tc.conflict && after.Value.Tasks[0].State != stage.docs {
					t.Errorf("the refused order left the task %s, %v", after.Value.Tasks[0].State, err)
				}
			})
		}
	}
}

package tui

import (
	"strings"
	"testing"
	"time"

	"github.com/Zen1th53/marshal/internal/app"
	"github.com/Zen1th53/marshal/internal/marshal"
	boardmodel "github.com/Zen1th53/marshal/internal/tui/board/model"
)

// closedFlow is a run the owner closed without delivering, with its tasks in
// the given states.
func closedFlow(states ...boardmodel.TaskState) flowIn {
	run := marshal.Run{State: marshal.Closed, Settings: marshal.DefaultSettings(), DeliveryKind: app.DeliveryNotDelivered, TargetRef: "refs/heads/main"}
	in := flowIn{now: time.Now(), hasRun: true, run: run, panel: &MarshalPanel{RunID: "RUN-1"}}
	for _, state := range states {
		in.v.board.Tasks = append(in.v.board.Tasks, boardmodel.TaskRow{State: state})
	}
	return in
}

// The stage line of a closed run ticks only what happened.
func TestClosedRunTicksOnlyFinishedStages(t *testing.T) {
	for _, c := range []struct {
		name                 string
		states               []boardmodel.TaskState
		build, review, merge string
	}{
		{"stopped in the build", []boardmodel.TaskState{boardmodel.TaskWorking}, "todo", "todo", "todo"},
		{"one of two built", []boardmodel.TaskState{boardmodel.TaskAccepted, boardmodel.TaskQueued}, "todo", "todo", "todo"},
		{"built, not reviewed", []boardmodel.TaskState{boardmodel.TaskReview}, "done", "todo", "todo"},
		{"accepted, not merged", []boardmodel.TaskState{boardmodel.TaskAccepted, boardmodel.TaskAccepted}, "done", "done", "todo"},
		{"merged, not delivered", []boardmodel.TaskState{boardmodel.TaskMerged}, "done", "done", "todo"},
		{"no task", nil, "todo", "todo", "todo"},
	} {
		in := closedFlow(c.states...)
		stages := flowStages(in, countTasks(in.v.board.Tasks))
		if stages[stageTasks].State != "done" {
			t.Errorf("%s: planning = %q", c.name, stages[stageTasks].State)
		}
		if b, r, m := stages[stageBuild].State, stages[stageRev].State, stages[stageMerge].State; b != c.build || r != c.review || m != c.merge {
			t.Errorf("%s: build %q review %q merge %q, want %q %q %q", c.name, b, r, m, c.build, c.review, c.merge)
		}
	}
	// A delivered run still ticks every stage.
	in := closedFlow(boardmodel.TaskMerged)
	in.run.DeliveryKind = ""
	for _, stage := range flowStages(in, countTasks(in.v.board.Tasks)) {
		if stage.State != "done" {
			t.Errorf("delivered run: %s = %q", stage.Name, stage.State)
		}
	}
}

// An architecture revision the owner never accepted is not ticked.
func TestClosedRunDoesNotTickAnUnacceptedArchitecture(t *testing.T) {
	in := closedFlow(boardmodel.TaskWorking)
	in.archRev = 2
	if stage := flowStages(in, countTasks(in.v.board.Tasks))[stageArch]; stage.State != "todo" {
		t.Fatalf("architecture = %+v", stage)
	}
	in.archAccepted = true
	if stage := flowStages(in, countTasks(in.v.board.Tasks))[stageArch]; stage.State != "done" {
		t.Fatalf("accepted architecture = %+v", stage)
	}
}

// With nothing merged, no line names the integration branch: it was never
// created.
func TestClosedRunWithNothingMergedNamesNoIntegrationBranch(t *testing.T) {
	in := closedFlow(boardmodel.TaskWorking)
	work := flowWork(in)
	if !strings.Contains(work, "closed · not delivered") || strings.Contains(work, "integration") {
		t.Fatalf("work line: %q", work)
	}
	if branch := notDeliveredBranch(in); branch != "" {
		t.Fatalf("the Board names %q", branch)
	}
}

package tui

import (
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/Zen1th53/marshal/internal/board/vm"
	"github.com/Zen1th53/marshal/internal/marshal"
	boardmodel "github.com/Zen1th53/marshal/internal/tui/board/model"
)

// A build whose Marshal was killed is queued again. It must read as
// interrupted, not as an order nobody has started, until it is built again.
func TestCutOffBuildReadsInterrupted(t *testing.T) {
	w := &Workspace{}
	in, run := manualIdleFlow(w, marshal.Queued)
	now := time.Now()
	cut := marshal.ManualAttempt{RequestID: "cut", RunID: "R-1", TaskID: "order-1", Stage: "build",
		Phase: "collecting worker result", Started: now, Finished: now, Outcome: marshal.ManualInterrupted}
	cut.KeepCheckout("/p/.marshal/worktrees/order-1")
	c := vm.CutOffBuild(run.Tasks[0], []marshal.ManualAttempt{cut}, "/p")
	if c == nil {
		t.Fatal("the interrupted attempt is not a cut-off build")
	}
	// The window that lost its Marshal remembers a broken connection.
	w.noteManualRefusal("R-1", "order-1", true, errors.New("connection reset"))
	in.v.cutOffs = map[string]vm.CutOff{"order-1": *c}
	w.applyManualFlow(&in)
	if from, ok := fromYou(in); ok || from != "order-1 build was interrupted: build it again" {
		t.Errorf("from you = %q (ok=%v)", from, ok)
	}
	row := flowTasks(in)[0]
	if row.Note != vm.CutOffNote || row.Waiting == nil || row.Waiting.Inspect != "" ||
		!strings.Contains(row.Waiting.Label, "interrupted") || !strings.Contains(row.Waiting.Label, "kept in .marshal/worktrees/order-1") {
		t.Errorf("task row = %+v, waits %+v", row, row.Waiting)
	}
	if work := flowRunWork(in); work != "1 interrupted" {
		t.Errorf("work = %q", work)
	}
	newer := marshal.ManualAttempt{TaskID: "order-1", Stage: "build", Started: now}
	if vm.CutOffBuild(run.Tasks[0], []marshal.ManualAttempt{newer, cut}, "/p") != nil {
		t.Error("a build ordered again still reads as interrupted")
	}
}

// An Auto run whose Marshal was killed is not running: nothing goes on until
// it is continued.
func TestCutOffAutoRunIsNotRunning(t *testing.T) {
	run := marshal.Run{State: marshal.Dispatching, Settings: marshal.Settings{WorkMode: marshal.WorkModeAuto},
		Tasks: []marshal.Task{{PlanTaskID: "docs", State: marshal.Dispatched}}}
	for _, driving := range []bool{false, true} {
		b := boardmodel.Project(boardmodel.Snapshot{RunID: "R-1", Run: run, Driving: driving}, nil)
		in := flowIn{hasRun: true, run: run, v: boardVisual{board: b}}
		state, _ := flowState(in)
		from, _ := fromYou(in)
		if cut := !driving; cut != (state == "NOT RUNNING") || cut != strings.Contains(from, "docs build was interrupted") ||
			cut != (flowRunWork(in) == "1 interrupted") || cut != (flowTasks(in)[0].Note == vm.CutOffNote) {
			t.Errorf("driving %v: state %q, from you %q, work %q, row %+v", driving, state, from, flowRunWork(in), flowTasks(in)[0])
		}
	}
}

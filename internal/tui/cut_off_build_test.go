package tui

import (
	"errors"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/Zen1th53/marshal/internal/board/vm"
	"github.com/Zen1th53/marshal/internal/marshal"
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

// An Auto run whose background Marshal was killed is not running: it says that
// the build was interrupted, and y continues it.
func TestCutOffAutoRunOffersContinue(t *testing.T) {
	run := marshal.Run{State: marshal.Dispatching, Settings: marshal.Settings{WorkMode: marshal.WorkModeAuto},
		Tasks: []marshal.Task{{PlanTaskID: "docs", State: marshal.Dispatched}}}
	w := &Workspace{executionClient: &mutationClient{}}
	p := newMarshalPanel("R-1", "codex", run, "")
	v := w.stopVisual(p)
	stop, ok := v.stopNotice()
	if !ok || stop.reason != "docs build was interrupted and nothing is working on it." || !slices.Equal(stop.commands, []string{"continue"}) {
		t.Fatalf("stop = %+v (%v)", stop, ok)
	}
	in := flowIn{hasRun: true, panel: p, run: run, v: v}
	if state, _ := flowState(in); state == "RUNNING" || flowRunWork(in) != "1 interrupted" || flowTasks(in)[0].Note != vm.CutOffNote {
		t.Errorf("state %q, work %q, row %+v", state, flowRunWork(in), flowTasks(in)[0])
	}
	p.Board.Run.Driving = true
	if _, ok := w.runStall(p); ok {
		t.Error("a run that is driven reads as interrupted")
	}
}

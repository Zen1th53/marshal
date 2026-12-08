package tui

import (
	"strings"
	"testing"
	"time"

	"github.com/Zen1th53/marshal/internal/marshal"
	boardmodel "github.com/Zen1th53/marshal/internal/tui/board/model"
	"github.com/Zen1th53/marshal/internal/webboard"
)

// The header, the vitals row and the Run page's providers count the same
// workers: the live lanes. The Run page counted every task the run still
// called dispatched, so a worker whose window was gone showed as a lane there
// while the header said fewer workers.
func TestWorkerCountsAgreeBetweenHeaderAndRunPage(t *testing.T) {
	w := quitTestWorkspace(t)
	run := marshal.Run{State: marshal.Dispatching, PlanID: "PLAN-1", Tasks: []marshal.Task{
		{PlanTaskID: "T1", Title: "one", Worker: "claude", State: marshal.Dispatched},
		{PlanTaskID: "T2", Title: "two", Worker: "codex", State: marshal.Dispatched},
		{PlanTaskID: "T3", Title: "three", Worker: "codex", State: marshal.Merged},
	}}
	p := newMarshalPanel("R-1", "claude", run, "")
	w.tmuxMu.Lock()
	// Only T1 has a worker; T2's window is gone.
	w.tmuxActiveWins["task-T1"] = &activeTmuxAgent{id: "task-T1", role: "task", runID: "R-1", taskID: "T1", provider: "claude", paneID: "%5", state: "working"}
	w.tmuxMu.Unlock()
	p.Board = w.projectBoard(p, nil)
	w.setMarshalPanel(p)

	header := 0
	for _, l := range p.Board.Lanes {
		if liveLane(l) {
			header++
		}
	}
	board := w.boardV2()
	if board.Top.Workers != 1 || !strings.HasPrefix(homeWork(board), "1 building · 0 reviewing") || webboard.FromBoard(board).Top.Workers != 1 {
		t.Fatalf("running workers disagree: TUI %q, Web %d", homeWork(board), webboard.FromBoard(board).Top.Workers)
	}
	byProvider := w.v2MarshalInput(time.Now()).Lanes
	total := 0
	for _, n := range byProvider {
		total += n
	}
	if header != 1 || total != header || byProvider["claude"] != 1 || byProvider["codex"] != 0 {
		t.Fatalf("header counts %d workers, the Run page %v", header, byProvider)
	}
}

func TestNowCountsWorkerLanesRatherThanDispatchedTasks(t *testing.T) {
	run := marshal.Run{State: marshal.Dispatching, Tasks: []marshal.Task{
		waitTask("active", marshal.Dispatched), waitTask("exited", marshal.Dispatched), waitTask("review", marshal.HandedIn),
	}}
	in := waitInput(run, []boardmodel.Worker{
		{ID: "claude-1", Provider: "claude", TaskID: "active"},
		{ID: "review-pane", Provider: "claude", TaskID: "review"},
	}, nil, nil)
	if top, work := flowTop(in), flowWork(in); top.Workers != 1 || !strings.HasPrefix(work, "1 building · 1 reviewing") {
		t.Fatalf("worker count disagrees with the one worker lane: top=%d, Now=%q", top.Workers, work)
	}
}

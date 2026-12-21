package tui

import (
	"testing"

	"github.com/Zen1th53/marshal/internal/board/vm"
	"github.com/Zen1th53/marshal/internal/marshal"
	"github.com/Zen1th53/marshal/internal/model"
	"github.com/Zen1th53/marshal/internal/webboard"
)

func TestConsoleRunIdentity(t *testing.T) {
	w := activeGoalBoardWorkspace(t, nil, "session-private")
	defer w.Close()
	panel := func(id, task string, state marshal.RunState) *MarshalPanel {
		run := marshal.Run{State: state, Settings: marshal.DefaultSettings(), Tasks: []marshal.Task{
			{PlanTaskID: task, Title: task, State: marshal.Queued},
		}}
		if state == marshal.Closed {
			run.Tasks[0].State = marshal.Merged
		}
		return newMarshalPanel(id, "claude", run, "")
	}
	first := panel("RUN-1796971328144061000", "first", marshal.Dispatching)
	next := panel("RUN-1796971328144062000", "next", marshal.Dispatching)
	last := panel("RUN-1796971328144063000", "last", marshal.Closed)
	old := panel("RUN-1796971328144060000", "old", marshal.Closed)
	w.manualRunHistory.Store(&[]finishedRun{{panel: old}})
	w.lastRun.Store(&finishedRun{panel: last, revision: 1})
	publish := func(p *MarshalPanel, goal model.GoalContract) {
		w.mu.Lock()
		w.state.Marshal, w.state.Goal = p, goal
		w.mu.Unlock()
	}
	check := func(b vm.Board, want *MarshalPanel, finished bool) {
		t.Helper()
		f := webboard.FromBoard(b)
		id := ""
		if want != nil {
			id = want.RunID
			if len(f.Tasks) == 0 || f.Tasks[0].ID != want.run.Tasks[0].PlanTaskID {
				t.Fatalf("wrong tasks for %q: %+v", id, f.Tasks)
			}
		}
		if b.CurrentRunID != id || f.CurrentRunID != id || f.LastRun != finished || f.Act != nil {
			t.Fatalf("board %q, frame %q, last %t, actions %t; want %q, last %t without actions",
				b.CurrentRunID, f.CurrentRunID, f.LastRun, f.Act != nil, id, finished)
		}
	}

	publish(first, model.GoalContract{})
	captured := w.flowInputs()
	publish(next, model.GoalContract{})
	var b vm.Board
	w.collectV2Flow(&b, captured)
	check(b, first, false)
	check(w.webBoardFrame(), next, false)

	// A missing or mismatched source must clear even a reused Board.
	mismatch := captured
	mismatch.panel = next
	w.collectV2Flow(&b, mismatch)
	check(b, nil, false)
	stale := captured
	stale.v.board.Stale = true
	w.collectV2Flow(&b, stale)
	check(b, nil, false)
	draft := &MarshalPanel{RunID: next.RunID, State: marshal.Drafting}
	draft.Board.Run.ID = draft.RunID
	publish(draft, model.GoalContract{})
	check(w.webBoardFrame(), nil, false)
	for _, id := range []string{"", "session-private", "arbitrary", "RUN-1?token=private", "/private/project"} {
		publish(panel(id, "unknown", marshal.Dispatching), model.GoalContract{})
		check(w.webBoardFrame(), nil, false)
	}

	publish(nil, model.GoalContract{})
	check(w.webBoardFrame(), last, true)
	publish(nil, model.GoalContract{ID: "new-goal", OriginalRequest: "start again"})
	check(w.webBoardFrame(), nil, false)
	w.lastRun.Store(nil)
	publish(nil, model.GoalContract{})
	check(w.webBoardFrame(), nil, false)
}

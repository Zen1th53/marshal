package tui

import "github.com/Zen1th53/marshal/internal/marshal"

// askMoot reports whether the run moved on from what an open ask was about:
// the run closed, left a pause, or merged one more task. The question was
// answered some other way or its condition no longer holds, so the card must
// not stay on the Board as "your turn".
func askMoot(prev, cur *MarshalPanel) bool {
	if prev == nil || cur == nil || prev.RunID != cur.RunID {
		return false
	}
	if prev.run.State != marshal.Closed && cur.run.State == marshal.Closed {
		return true
	}
	if prev.run.State == marshal.AwaitingUser && cur.run.State != marshal.AwaitingUser && cur.run.State != "" {
		return true
	}
	return mergedTaskCount(cur.run) > mergedTaskCount(prev.run)
}

func mergedTaskCount(run marshal.Run) int {
	n := 0
	for _, t := range run.Tasks {
		if t.State == marshal.Merged {
			n++
		}
	}
	return n
}

// clearMootAsk closes an open ask card the run has moved past.
func (w *Workspace) clearMootAsk(prev, cur *MarshalPanel) {
	if askMoot(prev, cur) {
		if card := w.currentAsk(); card != nil && !card.answerPending() {
			w.clearAsk()
		}
	}
}

// runSuperseded reports whether cur is a new run that took over from a run
// that had finished: the goal that led to cur is planned and approved, so
// the questions and the requirements card of that goal, and the finished
// run's "what next?", no longer wait for the owner.
func runSuperseded(prev, cur *MarshalPanel) bool {
	return prev != nil && cur != nil && cur.RunID != "" && prev.RunID != cur.RunID &&
		prev.run.State == marshal.Closed && cur.run.State != marshal.Closed && cur.run.State != ""
}

// retireSupersededCards retires the decision cards that belong to an
// earlier run or goal when cur is published: a "what next?" card of another
// run once cur is a run that is not done, and, when cur takes over from a
// finished run, the open question and requirements card raised before it.
// A question raised after cur took over is cur's own and stays.
func (w *Workspace) retireSupersededCards(prev, cur *MarshalPanel) {
	if cur == nil || cur.RunID == "" || cur.run.State == marshal.Closed || cur.run.State == "" {
		return
	}
	if next := w.currentNext(); next != nil && next.RunID != cur.RunID {
		w.clearNext()
	}
	if !runSuperseded(prev, cur) {
		return
	}
	if w.currentAsk() != nil {
		w.clearAsk()
	}
	if w.currentReq() != nil {
		w.clearReq()
	}
}

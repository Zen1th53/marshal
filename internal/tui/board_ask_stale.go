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
	if askMoot(prev, cur) && w.currentAsk() != nil {
		w.clearAsk()
	}
}

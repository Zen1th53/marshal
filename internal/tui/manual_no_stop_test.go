package tui

import (
	"testing"

	"github.com/Zen1th53/marshal/internal/marshal"
)

// In Manual mode a task the review sent back, or moved to another model,
// waits for the owner's next order: the Board must not call that a stopped
// or stalled run that needs a resume. The same task in Auto mode is a stall.
func TestManualReturnedTaskIsNotARunStop(t *testing.T) {
	for _, state := range []marshal.TaskState{marshal.Returned, marshal.Reassigned, marshal.Escalated} {
		w := emptyBoardWorkspace(t)
		p := demoStallPanel(marshal.Reviewing)
		p.run.Tasks[0].State = state
		p = newMarshalPanel(p.RunID, "claude", p.run, "")
		if _, ok := w.runStall(p); !ok {
			t.Fatalf("Auto: %s task with nothing working is not a stall", state)
		}
		p.run.Settings.WorkMode = marshal.WorkModeManual
		p = newMarshalPanel(p.RunID, "claude", p.run, "")
		if s, ok := w.runStall(p); ok {
			t.Fatalf("Manual: %s task reads as a run stop: %+v", state, s)
		}
		if s, ok := w.stopVisual(p).stopNotice(); ok {
			t.Fatalf("Manual: %s task shows a stop notice: %+v", state, s)
		}
	}
}

// A restart in Manual mode never tells the Marshal to resume a review by
// itself: the review is the owner's order.
func TestManualRecoveredReviewDoesNotWakeTheMarshal(t *testing.T) {
	w := emptyBoardWorkspace(t)
	p := demoStallPanel(marshal.Reviewing)
	p.run.Tasks[0].State = marshal.HandedIn
	p.run.Settings.WorkMode = marshal.WorkModeManual
	var notices []string
	w.draftTell = func(s string) { notices = append(notices, s) }
	w.wakeRecoveredReview(p.RunID, p.run)
	if len(notices) != 0 {
		t.Fatalf("Manual restart told the Marshal to act: %q", notices)
	}
}

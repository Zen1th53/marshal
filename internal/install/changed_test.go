package install

import (
	"context"
	"sync"
	"testing"
)

func rang(c <-chan struct{}) bool {
	select {
	case _, open := <-c:
		return open
	default:
		return false
	}
}

// A question that one window has answered must not stay open in the other.
func TestEveryWindowHearsWhatOneHasSettled(t *testing.T) {
	choice := ""
	h, n, _ := connected(t, &choice)
	leaveCrash(t, n.Folder)
	ctx, cancel := context.WithCancel(t.Context())
	page, terminal := h.Changed(ctx), h.Changed(ctx)

	q, _ := h.Crashed(ctx)
	h.EarlierReports()
	h.NewVersion(ctx)
	if q == nil || rang(page) || rang(terminal) {
		t.Fatalf("question %+v, or asking has signalled", q)
	}
	h.AnswerCrash(ctx, q.ID, "once")
	if !rang(page) || !rang(terminal) {
		t.Error("not every window heard of the answer")
	}
	if again, _ := h.Crashed(ctx); again != nil {
		t.Error("the question is still open")
	}
	d, _ := h.PrepareBugReport("It stopped")
	h.KeepBugReport(d.ID)
	h.SendBugReport(ctx, d.ID) // nobody has read the signal before
	if !rang(page) || rang(page) || !rang(terminal) {
		t.Error("two reports are not one signal for each window")
	}
	cancel()
	for range page { // ends only when it is closed
	}
	h.SendBugReport(t.Context(), d.ID) // nobody listens any more
}

// The signal makes all windows ask at the same moment.
func TestWindowsThatAskTogetherGetTheSameQuestion(t *testing.T) {
	choice := ""
	h, n, _ := connected(t, &choice)
	leaveCrash(t, n.Folder)
	first, _ := h.Crashed(t.Context())
	var all sync.WaitGroup
	for range 8 {
		all.Go(func() {
			for range 50 {
				if q, _ := h.Crashed(t.Context()); q == nil || q.ID != first.ID {
					t.Errorf("a window got %+v", q)
					return
				}
			}
		})
	}
	all.Wait()
}

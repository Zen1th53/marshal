package terminal

import (
	"context"
	"errors"
	"testing"
	"time"
)

// Where work goes on without the window, closing it stops nothing: the end of its contexts has
// ErrLeft as its cause. The other way ends everything and Marshal too.
func TestTwoWaysToQuit(t *testing.T) {
	for label, left := range map[string]bool{"[ Close this window, the work goes on ]": true, "[ Stop everything and quit ]": false} {
		w, needs := joined()
		ended := make(chan bool, 1)
		needs.WorkGoesOn, needs.End = true, func() { ended <- true }
		s := sit(t, needs)
		s.say(w, "dig")
		var turn context.Context
		s.within(func(k *window) bool { turn = k.ctx; return true })
		s.tap("[ Quit ]")
		s.sees("1 reply is still coming.")
		s.show("QUIT")
		s.tap(label)
		if !left {
			<-turn.Done()
			close(w.stream)
		}
		select {
		case <-s.left:
		case <-time.After(3 * time.Second):
			t.Fatal("the window stays")
		}
		if errors.Is(context.Cause(turn), ErrLeft) != left || (len(ended) == 0) != left {
			t.Errorf("%s: the cause is %v, Marshal ended %v", label, context.Cause(turn), len(ended) == 1)
		}
		if left {
			close(w.stream)
		}
	}
}

// Quit asks while a reply is coming, "Stay" stays, and a worker of another
// Marshal is no reason to ask.
func TestQuitAsks(t *testing.T) {
	w, needs := joined()
	needs.Work.Runs = func() ([]Run, error) { return []Run{{ID: "far", State: RunRunning}}, nil }
	needs.Work.Watch = func(context.Context, string) (<-chan Event, bool) { return nil, false }
	s := sit(t, needs)
	s.say(w, "hello")
	s.tap("[ Quit ]")
	s.sees("1 reply is still coming.")
	s.show("QUIT")
	s.click("[ Quit ]") // the second half of a double click
	s.tap("[ Stay ]")
	s.loses("Quit Marshal?")
	w.stream <- Event{Kind: Finished, Facts: Facts{Engine: "one"}}
	close(w.stream)
	s.sees("Ready")
	s.tap("[ Quit ]")
	<-s.left
}

// Ctrl+C asks too where there is nothing to stop, and leaves the second time.
func TestInterruptAsks(t *testing.T) {
	_, needs := joined()
	needs.Work.Runs = func() ([]Run, error) { return []Run{{ID: "b", State: RunRunning}}, nil }
	s := sit(t, needs)
	s.sees("Ready")
	s.press("\x03")
	s.sees("1 piece of work is still being done.")
	s.press("\x03")
	<-s.left
}

// A message that could not be handed over would be lost, so Quit asks.
func TestQuitAsksForWhatWasNotKept(t *testing.T) {
	w, needs := joined()
	no := func(context.Context, string, string) error { return nil }
	needs.Queue = Queue{List: func(context.Context, string) ([]Queued, error) { return nil, nil },
		Add:    func(context.Context, Message) error { return errors.New("no room") },
		Change: func(context.Context, string, string, string) error { return nil },
		Move:   func(context.Context, string, string, string) error { return nil }, Remove: no, SendNow: no}
	s := sit(t, needs)
	s.say(w, "first")
	w.stream <- Event{Kind: TextPiece, Conversation: "c5", Text: "Hm."}
	s.sees("Hm.")
	s.press("keep me")
	s.sees("[ + ] keep me")
	s.press("\r")
	s.sees("It waits in this window only.")
	s.tap("[ Stop ]")
	close(w.stream)
	s.sees("Not sent yet")
	s.tap("[ Quit ]")
	s.sees("1 message has not been sent yet and would be lost.")
}

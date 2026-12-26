package terminal

import (
	"context"
	"errors"
	"testing"
	"time"
)

// Quit says that closing stops the work, and one click does both.
func TestQuitStopsTheWork(t *testing.T) {
	w, needs := joined()
	s := sit(t, needs)
	s.say(w, "dig")
	var turn context.Context
	s.within(func(k *window) bool { turn = k.ctx; return true })
	s.tap("[ Quit ]")
	s.sees("1 reply is still coming.")
	s.sees("Closing Marshal stops the work that is running.")
	s.show("QUIT")
	s.tap("[ Stop everything and quit ]")
	select {
	case <-turn.Done():
	case <-time.After(3 * time.Second):
		t.Fatal("the work goes on")
	}
	close(w.stream)
	select {
	case <-s.left:
	case <-time.After(3 * time.Second):
		t.Fatal("the window stays")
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
		Change: func(context.Context, string, string, string, string) error { return nil },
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
	s.loses("Closing Marshal stops")
}

// A map can be the only work running. The warning survives a resize in either direction.
func TestQuitWhileDrawing(t *testing.T) {
	_, needs := joined()
	needs.Busy = func() bool { return true }
	s := sit(t, needs)
	s.sees("Ready")
	s.device.Resize(24, 9)
	s.sees("Marshal needs more room")
	s.tap("[ Quit ]")
	s.sees("Quit stops work.")
	s.tap("[ Stay ]")
	s.sees("Marshal needs more room")
	s.tap("[ Quit ]")
	s.sees("Quit stops work.")
	s.device.Resize(100, 30)
	s.sees("Closing Marshal stops the work that is running.")
	s.device.Resize(18, 1)
	s.sees("Enlarge to quit")
	s.press("\x03")
	s.taken() // The interrupt belongs to the frame that cannot show the warning.
	s.device.Resize(80, 8)
	s.sees("Quit stops work.")
	s.tap("[ Quit ]")
	select {
	case <-s.left:
	case <-time.After(3 * time.Second):
		t.Fatal("the window stays")
	}
}

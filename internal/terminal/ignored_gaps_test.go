package terminal

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/Zen1th53/marshal/internal/terminal/actions"
	"github.com/Zen1th53/marshal/internal/terminal/device"
	"github.com/Zen1th53/marshal/internal/terminal/screen"
)

// handed is a window that the test paints and clicks by itself, with its own clock. The menu
// is open and has been looked at.
type handed struct {
	*window
	t     *testing.T
	glass *glass
	at    time.Time
}

func byHand(t *testing.T, cols int) *handed {
	_, needs := newWorld("garden")
	g := newGlass(cols, 30)
	h := &handed{window: newWindow(needs, device.Attach(strings.NewReader(""), g, cols, 30)), t: t, glass: g,
		at: time.Date(2026, 1, 5, 14, 2, 0, 0, time.Local)}
	h.cols, h.rows, h.ctx = cols, 30, context.Background()
	h.now = func() time.Time { return h.at }
	h.openMenu()
	h.paint()
	h.at = h.at.Add(time.Second)
	return h
}

func (h *handed) spot(id string) (int, int) {
	h.t.Helper()
	for y := range 30 {
		for x := range h.cols {
			if h.frame.At(x, y) == id {
				return x, y
			}
		}
	}
	h.t.Fatalf("no %q:\n%s", id, h.glass.text())
	return 0, 0
}

func (h *handed) hit(x, y int) {
	h.happened(device.Event{Kind: device.Click, X: x, Y: y}, true)
	h.paint()
}

// move lets the page move by itself.
func (h *handed) move() {
	h.moved = h.now()
	h.paint()
}

// An early click does not wipe a line that may not have been read yet.
func TestAnEarlyClickKeepsTheLineThatIsThere(t *testing.T) {
	h := byHand(t, 100)
	x, y := h.spot(actions.Security)
	h.notice = "It is remembered."
	h.move()
	h.hit(x, y)
	if h.notice != "It is remembered." {
		t.Fatalf("the line is %q", h.notice)
	}
}

// A click on nothing is not the first half of a double click on a button.
func TestAClickOnNothingDoesNotHushTheNextOne(t *testing.T) {
	h := byHand(t, 100)
	x, y := h.spot(actions.Security)
	bx, by := h.spot("")
	h.hit(bx, by)
	h.move()
	h.hit(x, y)
	if h.notice != tooSoon {
		t.Fatalf("the line is %q", h.notice)
	}
}

// The button that was aimed at can be gone, with nothing in its place.
func TestAClickWhereAButtonStoodIsSaid(t *testing.T) {
	h := byHand(t, 100)
	x, y := h.spot(actions.Security)
	h.page = nil
	h.move()
	if h.frame.At(x, y) != "" || h.stood.At(x, y) != actions.Security {
		t.Fatalf("now %q, before %q", h.frame.At(x, y), h.stood.At(x, y))
	}
	h.hit(x, y)
	if h.notice != tooSoon {
		t.Fatalf("the line is %q", h.notice)
	}
}

// Both halves of a double click on a button that goes away: nothing is said.
func TestTheSecondHalfOfADoubleClickIsSilent(t *testing.T) {
	h := byHand(t, 100)
	x, y := h.spot(screen.Close)
	h.hit(x, y)
	h.at = h.at.Add(100 * time.Millisecond)
	h.hit(x, y)
	if h.page != nil || h.notice != "" {
		t.Fatalf("the line is %q", h.notice)
	}
}

// Send comes back where Stop stood. "Click again" would send what is in the box.
func TestAnEarlyClickOnSendDoesNotAskForAnother(t *testing.T) {
	h := byHand(t, 100)
	h.page = nil
	h.draft.Insert("water the beans")
	h.paint()
	x, y := h.spot(screen.Send)
	h.freed = h.now()
	h.hit(x, y)
	if h.notice != "The reply had just ended, so your click did nothing." || h.draft.String() == "" {
		t.Fatalf("the line is %q", h.notice)
	}
}

// Stop comes where Send stood. "Click again" would stop what has only now begun.
func TestAnEarlyClickOnStopDoesNotAskForAnother(t *testing.T) {
	h := byHand(t, 100)
	h.page = nil
	h.draft.Insert("water the beans")
	h.send()
	h.paint()
	x, y := h.spot(actions.Stop)
	h.hit(x, y)
	if h.notice != "The reply had just begun, so your click did nothing." || h.main.turn.stopped {
		t.Fatalf("the line is %q", h.notice)
	}
}

// In a narrow window, where the page lies over the conversation, the line is still whole.
func TestTheEarlyClickLineIsWholeWhenNarrow(t *testing.T) {
	for _, cols := range []int{40, 60, 68} {
		h := byHand(t, cols)
		x, y := h.spot(actions.Security)
		h.move()
		h.hit(x, y)
		if text := h.glass.text(); !strings.Contains(text, "Click again.") {
			t.Errorf("%d columns:\n%s", cols, text)
		}
	}
}

// The lines for Send and Stop are whole in a narrow window too.
func TestTheEarlyClickOnSendIsWholeWhenNarrow(t *testing.T) {
	h := byHand(t, 40)
	h.page = nil
	h.draft.Insert("water the beans")
	h.paint()
	x, y := h.spot(screen.Send)
	h.freed = h.now()
	h.hit(x, y)
	if text := h.glass.text(); !strings.Contains(text, "The reply had just ended.") {
		t.Fatal(text)
	}
}

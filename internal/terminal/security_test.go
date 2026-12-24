package terminal

import (
	"context"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/Zen1th53/marshal/internal/terminal/actions"
	"github.com/Zen1th53/marshal/internal/terminal/device"
)

func TestSecurityIsLocked(t *testing.T) {
	entries := actions.Menu(actions.Now{})
	if i := slices.IndexFunc(entries, func(e actions.Entry) bool { return e.ID == actions.Security }); i < 0 || !entries[i].Locked {
		t.Fatalf("Security is not a locked entry: %v", entries)
	}

	w, needs := newWorld("garden")
	s := sit(t, needs)
	s.click("[ Actions ]")
	s.sees("Security")
	s.pass(time.Second)
	_, row, _ := s.glass.find("Security")
	if line := strings.Split(s.glass.text(), "\n")[row-1]; !strings.Contains(line, "Soon") {
		t.Fatalf("no Soon beside Security: %q", line)
	}
	s.show("menu")
	s.click("Security")
	s.sees(actions.SecurityLine)
	s.show("clicked")
	if text := s.glass.text(); strings.Contains(text, "New conversation  ") || strings.Contains(text, "Soon  ") {
		t.Fatalf("the menu is still there:\n%s", text)
	}
	if len(w.sent)+len(w.chosen)+len(w.opened)+len(w.browser) > 0 {
		t.Fatal("the locked entry did something")
	}
}

// The second half of a double click on the entry must not take the line away.
func TestSecurityLineStays(t *testing.T) {
	_, needs := newWorld("garden")
	w := newWindow(needs, device.Attach(strings.NewReader(""), newGlass(100, 30), 100, 30), true)
	w.cols, w.rows, w.ctx = 100, 30, context.Background()
	now := time.Date(2026, 1, 5, 14, 2, 0, 0, time.Local)
	w.now = func() time.Time { return now }
	w.openMenu()
	w.paint()
	now = now.Add(time.Second)
	for y := range 30 {
		for x := range 100 {
			if w.frame.At(x, y) == actions.Security {
				for range 2 {
					w.happened(device.Event{Kind: device.Click, X: x, Y: y}, true)
					w.paint()
				}
				if w.notice != actions.SecurityLine || w.page != nil {
					t.Fatalf("after a double click the line is %q", w.notice)
				}
				return
			}
		}
	}
	t.Fatal("nothing to click for Security")
}

package tui

import (
	"testing"
	"time"

	"github.com/Zen1th53/marshal/internal/app/control"
)

// Web and terminal retry a task in both work modes.
func TestWebRetryInAuto(t *testing.T) {
	w, _ := realControlWorkspace(t, "SESSION-web-retry", false)
	if _, err := w.ExecuteCommand(t.Context(), "/marshal settings work-mode auto"); err != nil {
		t.Fatal(err)
	}
	const manual = "This Board command needs Manual work mode."
	if r := w.webChatCommand("/marshal retry TASK-1"); r.Text == manual {
		t.Errorf("offered in Auto, answered: %+v", r)
	}
	if r := w.webChatCommand("/marshal merge TASK-1"); r.Text != manual {
		t.Errorf("merge in Auto: %+v", r)
	}
}

// A key that is held down answers one card, whatever pause the keyboard makes
// before the first repeat. A new press answers the next card.
func TestHeldKeyAnswersOneCard(t *testing.T) {
	for _, pause := range []time.Duration{33 * time.Millisecond, 250 * time.Millisecond, 660 * time.Millisecond} {
		w := emptyBoardWorkspace(t)
		t.Cleanup(w.Close)
		s := &handSession{w: w, id: "own", name: "Claude", asks: []control.PermissionRequest{{ID: "first", Tool: "Bash"}, {ID: "second", Tool: "Bash"}}}
		s.firstAskLocked()
		s.handFrame(100, 30)
		now := s.drawnAt.Add(handCardSettles)
		press := func() {
			card := s.drawn
			s.cardKey(KeyEvent{Type: KeyRune, Rune: 'y', At: now})
			s.handFrame(100, 30)
			if s.drawn != card {
				s.drawnAt = now
			}
		}
		press()
		now = now.Add(pause)
		for range 90 { // three seconds of repeats
			press()
			now = now.Add(33 * time.Millisecond)
		}
		if len(s.asks) != 1 {
			t.Fatalf("pause %v: a held key answered %d requests", pause, 2-len(s.asks))
		}
		now = now.Add(600 * time.Millisecond)
		if press(); len(s.asks) != 0 {
			t.Fatalf("pause %v: a new press did not answer", pause)
		}
	}
}

// Somebody who presses at an even pace is not taken for a held key for ever.
func TestEvenPressesAreNotAHeldKey(t *testing.T) {
	w := emptyBoardWorkspace(t)
	defer w.Close()
	start := time.Now()
	fresh := 0
	for i := range 6 {
		at := start.Add(time.Duration(i) * 600 * time.Millisecond)
		if w.keyDownAt(KeyEvent{Type: KeyRune, Rune: 'y', At: at}).Equal(at) {
			fresh++
		}
	}
	if fresh != 3 {
		t.Fatalf("%d of 6 presses count", fresh)
	}
	// Another key ends the hold.
	at := start.Add(4 * time.Second)
	w.keyDownAt(KeyEvent{Type: KeyRune, Rune: 'y', At: at})
	w.keyDownAt(KeyEvent{Type: KeyEsc, At: at.Add(100 * time.Millisecond)})
	if again := at.Add(200 * time.Millisecond); !w.keyDownAt(KeyEvent{Type: KeyRune, Rune: 'y', At: again}).Equal(again) {
		t.Fatal("a press after another key is taken for a repeat")
	}
}

// The same on the Board, where a key acts only once it has settled.
func TestHeldKeyDoesNotReachTheNextBoardCard(t *testing.T) {
	newTypingClock(t) // no key may act after this test
	w := emptyBoardWorkspace(t)
	t.Cleanup(w.Close)
	t.Cleanup(func() { v2Cards.Delete(w) })
	paint := func() {
		w.paintHome(boardVisual{theme: NewTheme(ThemeNoColor, true, true), now: time.Now()}, 120, 40)
	}
	taken := func(at time.Time) bool {
		w.typing.settle = nil
		w.handleBoardKey(KeyEvent{Type: KeyRune, Rune: 'y', At: at})
		return w.typing.settle != nil
	}
	dvInbox(w, "proxy.golang.org")
	paint()
	at := w.boardUI.cardAt.Add(handCardSettles)
	if !taken(at) {
		t.Fatal("the first card")
	}
	dvInbox(w, "example.org")
	paint()
	w.boardUI.cardAt = at.Add(keySettle)
	for i := range 60 {
		if now := at.Add(500*time.Millisecond + time.Duration(i)*33*time.Millisecond); taken(now) {
			t.Fatalf("a repeat after %v answers the next card", now.Sub(at))
		}
	}
	if !taken(at.Add(4 * time.Second)) {
		t.Fatal("a new press does not answer")
	}
}

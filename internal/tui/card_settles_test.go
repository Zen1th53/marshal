package tui

import (
	"testing"
	"time"

	"github.com/Zen1th53/marshal/internal/app/control"
	"github.com/Zen1th53/marshal/internal/tui/board/console"
	"github.com/Zen1th53/marshal/internal/tui/board/widgets/chat"
	"github.com/Zen1th53/marshal/internal/viewdata"
)

// A key answers a card only when that card was on the screen for a moment. The
// next one is there at once after an answer.

func TestOwnConversationCardSettles(t *testing.T) {
	w := emptyBoardWorkspace(t)
	defer w.Close()
	question := control.PermissionQuestion{ID: "q", Text: "Which?", FreeText: true, Options: []control.PermissionOption{{Label: "one"}, {Label: "two"}}}
	s := &handSession{w: w, id: "own", name: "Claude", asks: []control.PermissionRequest{
		{ID: "first", Tool: "Bash"}, {ID: "second", Tool: "Bash"},
		{ID: "third", NeedsAnswers: true, Questions: []control.PermissionQuestion{question, question}}}}
	s.firstAskLocked()
	late := handCardSettles
	press := func(event KeyEvent, after time.Duration) {
		w.typing.down = heldKey{} // each is a press of its own
		event.At = s.drawnAt.Add(after)
		s.cardKey(event)
	}
	yes, one, enter := KeyEvent{Type: KeyRune, Rune: 'y'}, KeyEvent{Type: KeyRune, Rune: '1'}, KeyEvent{Type: KeyEnter}
	waits := func(what string, asks, answers int) {
		t.Helper()
		s.mu.Lock()
		defer s.mu.Unlock()
		if len(s.asks) != asks || len(s.answers) != answers {
			t.Fatalf("%s: %d requests wait, %d answers", what, len(s.asks), len(s.answers))
		}
	}
	press(yes, time.Hour)
	waits("not drawn", 3, 0)
	s.handFrame(100, 30)
	press(yes, late-1)
	waits("just drawn", 3, 0)
	w.hand.open = s
	w.frameLines(100, 30)
	press(yes, time.Hour)
	waits("behind another screen", 3, 0)
	s.handFrame(100, 30)
	press(yes, late)
	waits("read", 2, 0)
	press(yes, time.Hour)
	waits("the next card, not drawn yet", 2, 0)
	s.handFrame(100, 30)
	press(yes, late-1)
	waits("the next card, just drawn", 2, 0)
	press(yes, late)
	waits("the next card, read", 1, 0)

	s.handFrame(100, 30)
	// The answers above are being sent, and a refused one writes to the view.
	compose := func(change func(*chat.View)) {
		s.mu.Lock()
		defer s.mu.Unlock()
		change(&s.view)
	}
	compose(func(v *chat.View) { v.Insert("a message to the agent") })
	press(enter, late-1)
	waits("Enter of a message", 1, 0)
	compose(func(v *chat.View) {
		if v.Text() != "a message to the agent" {
			t.Errorf("the message is now %q", v.Text())
		}
		v.Clear()
	})
	press(one, late)
	waits("first question", 1, 1)
	press(one, time.Hour)
	waits("second question, not drawn yet", 1, 1)
	s.handFrame(100, 30)
	press(one, late-1)
	waits("second question, just drawn", 1, 1)
	w.Close() // there is no host to take the answers
	press(one, late)
	waits("second question, read", 0, 0)
}

func TestBoardCardSettles(t *testing.T) {
	newTypingClock(t) // no key may act after this test
	for _, focused := range []bool{false, true} {
		w := emptyBoardWorkspace(t)
		t.Cleanup(w.Close)
		t.Cleanup(func() { v2Cards.Delete(w) })
		paint := func() {
			w.paintHome(boardVisual{theme: NewTheme(ThemeNoColor, true, true), now: time.Now()}, 120, 40)
		}
		taken := func(after time.Duration) bool {
			w.typing.settle, w.typing.down = nil, heldKey{}
			w.handleBoardKey(KeyEvent{Type: KeyRune, Rune: 'y', At: w.boardUI.cardAt.Add(after)})
			return w.typing.settle != nil
		}
		dvInbox(w, "proxy.golang.org")
		if focused {
			w.runBoardAction(t.Context(), "home.decide")
		}
		paint()
		if taken(handCardSettles-1) || !taken(handCardSettles) {
			t.Fatalf("focused %v: the first card", focused)
		}
		first := w.boardUI.cardAt
		dvInbox(w, "example.org")
		paint()
		if !w.boardUI.cardAt.After(first) || taken(handCardSettles-1) || !taken(handCardSettles) {
			t.Fatalf("focused %v: the card that took its place", focused)
		}
	}
}

func TestDidThisArriveSettles(t *testing.T) {
	newTypingClock(t)
	w := emptyBoardWorkspace(t)
	defer w.Close()
	w.attachConsole("owner")
	c := w.palette.consoleStatus
	c.keys, c.focus.keys = true, true
	log := newConsoleThreadLog()
	log.session, log.hosted = "chat-1", true
	log.queue = &control.MessageQueue{Messages: []control.QueuedMessage{{ID: "one", State: "uncertain", Text: "one"}, {ID: "two", State: "uncertain", Text: "two"}}}
	w.chat.mu.Lock()
	w.chat.tr = &consoleThreadTap{log: log}
	w.chat.mu.Unlock()
	defer func() {
		w.chat.mu.Lock()
		w.chat.tr = nil
		w.chat.mu.Unlock()
	}()
	c.delivery = consoleDelivery{conversation: "chat-1", open: true, at: "one"}
	draw := func() {
		c.deliveryRows(c.thread, boardVisual{theme: w.theme}, console.View{Cols: 100, Rows: 30, Keys: true}, 0)
	}
	taken := func(after time.Duration) bool {
		w.typing.settle, w.typing.down = nil, heldKey{}
		if !w.consoleDeliveryKey(KeyEvent{Type: KeyRune, Rune: 'y', At: c.delivery.drawnAt.Add(after)}) {
			t.Fatal("the list did not take the key")
		}
		return w.typing.settle != nil
	}
	draw()
	if taken(handCardSettles-1) || !taken(handCardSettles) {
		t.Fatal("the first message")
	}
	log.mu.Lock()
	log.queue = &control.MessageQueue{Messages: log.queue.Messages[1:]}
	log.mu.Unlock()
	if taken(time.Hour) {
		t.Fatal("a message that was not drawn yet")
	}
	draw()
	if taken(handCardSettles-1) || !taken(handCardSettles) {
		t.Fatal("the message that took its place")
	}
}

// The Security view asks for Enter. The question goes with its row.
func TestSecurityAnswerStaysWithItsRow(t *testing.T) {
	var s securityViewState
	s.snap.Overview.Egress = []viewdata.SecurityEgress{{Sequence: 1}, {Sequence: 2}}
	s.clampLocked()
	s.armed = 'A'
	s.clampLocked()
	if s.armed != 'A' {
		t.Fatal("the question went although its row is there")
	}
	s.snap.Overview.Egress = s.snap.Overview.Egress[1:]
	if s.clampLocked(); s.armed != 0 {
		t.Fatal("the answer for one row is now for another")
	}
}

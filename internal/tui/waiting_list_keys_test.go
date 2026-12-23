//go:build linux

package tui

import (
	"slices"
	"testing"

	"github.com/Zen1th53/marshal/internal/app/control"
	"github.com/Zen1th53/marshal/internal/tui/board/console"
)

// Each key of the list of waiting messages does its one thing to the message it
// stands on, once.
func TestWaitingListKeys(t *testing.T) {
	message := func(id control.Ref, state string, held bool) control.QueuedMessage {
		return control.QueuedMessage{ID: id, State: state, Text: control.Text("text of " + id), Revision: 7, Held: held}
	}
	for _, tc := range []struct {
		name  string
		queue []control.QueuedMessage
		keys  string
		want  control.SessionOperation // nil when nothing may happen
	}{
		{"send now", []control.QueuedMessage{message("one", "intent", false)}, "n", control.SendQueuedNow{Message: "one", Revision: 7}},
		{"send now a refused one", []control.QueuedMessage{message("one", "refused", false)}, "n", nil},
		{"remove once", []control.QueuedMessage{message("one", "intent", false)}, "d", nil},
		{"remove twice", []control.QueuedMessage{message("one", "intent", false)}, "dd", control.RemoveQueued{Message: "one", Revision: 7}},
		{"remove, another key, remove", []control.QueuedMessage{message("one", "intent", false)}, "dxd", nil},
		{"let the held ones go on", []control.QueuedMessage{message("one", "intent", true), message("two", "intent", false), message("three", "intent", true)}, "c",
			control.ContinueQueue{Held: []control.Ref{"one", "three"}}},
		{"nothing is held", []control.QueuedMessage{message("one", "intent", false)}, "c", nil},
		{"send again", []control.QueuedMessage{message("one", "uncertain", false)}, "a", control.SendMessageAgain{Message: "one"}},
		{"it arrived", []control.QueuedMessage{message("one", "uncertain", false)}, "y", control.MessageArrived{Message: "one"}},
		{"an uncertain one is not sent now or removed", []control.QueuedMessage{message("one", "uncertain", false)}, "ndd", nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			w, h := choosingComposer(t)
			w.uiEvents = make(chan func(), 8)
			w.focusNativeChat(false)
			w.attachConsole("owner")
			c := w.palette.consoleStatus
			c.keys, c.focus.keys = true, true
			log := newConsoleThreadLog()
			log.session, log.hosted, log.queue = "chat-1", true, &control.MessageQueue{Messages: tc.queue}
			w.chat.mu.Lock()
			w.chat.tr = &consoleThreadTap{log: log}
			w.chat.mu.Unlock()
			t.Cleanup(func() { w.chat.mu.Lock(); w.chat.tr = nil; w.chat.mu.Unlock() })
			c.delivery = consoleDelivery{conversation: "chat-1", open: true, at: "one"}
			for _, key := range tc.keys {
				// A key answers only what is on the screen.
				c.deliveryRows(c.thread, boardVisual{theme: w.theme}, console.View{Cols: 100, Rows: 30, Keys: true}, 0)
				if !w.consoleDeliveryKey(KeyEvent{Type: KeyRune, Rune: key}) {
					t.Fatalf("the list did not take %q", key)
				}
			}
			if tc.want == nil {
				if c.delivery.busy {
					t.Fatalf("%q does something", tc.keys)
				}
				return
			}
			chatWaitFor(t, "the operation", func() bool { return len(h.operations()) == 1 })
			(<-w.uiEvents)()
			got := h.operations()
			if again, ok := got[0].(control.SendMessageAgain); ok {
				if again.NewID == "" || again.NewID == again.Message {
					t.Fatalf("it is sent again as %q", again.NewID)
				}
				again.NewID = ""
				got[0] = again
			}
			held, isHeld := got[0].(control.ContinueQueue)
			if isHeld {
				if !slices.Equal(held.Held, tc.want.(control.ContinueQueue).Held) {
					t.Fatalf("let go %v", held.Held)
				}
			} else if got[0] != tc.want {
				t.Fatalf("the host did %#v", got[0])
			}
			if c.delivery.busy || c.delivery.note == "" {
				t.Fatalf("afterwards busy=%v, note %q", c.delivery.busy, c.delivery.note)
			}
		})
	}
}

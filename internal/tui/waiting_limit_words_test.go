//go:build linux

package tui

import (
	"strings"
	"testing"
	"time"

	"github.com/Zen1th53/marshal/internal/app/control"
	"github.com/Zen1th53/marshal/internal/tui/board/console"
)

// While messages wait for the provider's limit the terminal says so once and
// says when they go out, also with the list open. A message the owner holds
// back does not wait for the limit.
func TestWordsOfTheLimitWait(t *testing.T) {
	message := func(id control.Ref, held bool) control.QueuedMessage {
		return control.QueuedMessage{ID: id, State: "intent", Text: control.Text("text of " + id), Revision: 1, Held: held}
	}
	waits, held := message("one", false), message("two", true)
	until := time.Now().Add(90 * time.Minute)
	known, unknown := &control.QueueLimit{Until: &until}, &control.QueueLimit{}
	const (
		reached = "The provider's limit is reached"
		goesOut = "What waits goes out after the reset at "
		stays   = "reset not known. What waits stays until you send it."
	)
	for _, tc := range []struct {
		name     string
		messages []control.QueuedMessage
		limit    *control.QueueLimit
		says     string // "" when the limit is not named
		waiting  string // of the closed list
	}{
		{"one waits", []control.QueuedMessage{waits}, known, goesOut, "1 message waits"},
		{"one waits, reset not known", []control.QueuedMessage{waits}, unknown, stays, "1 message waits"},
		{"one waits, one is held", []control.QueuedMessage{waits, held}, known, goesOut, "held"},
		{"only a held one", []control.QueuedMessage{held}, known, "", "held"},
		{"no limit", []control.QueuedMessage{waits, held}, nil, "", "held"},
	} {
		for _, open := range []bool{false, true} {
			name := tc.name + ", list closed"
			if open {
				name = tc.name + ", list open"
			}
			t.Run(name, func(t *testing.T) {
				w, _ := choosingComposer(t)
				w.focusNativeChat(false)
				w.attachConsole("owner")
				c := w.palette.consoleStatus
				c.keys, c.focus.keys = true, true
				log := newConsoleThreadLog()
				log.session, log.hosted, log.queue = "chat-1", true, &control.MessageQueue{Messages: tc.messages, Limit: tc.limit}
				w.chat.mu.Lock()
				w.chat.tr = &consoleThreadTap{log: log}
				w.chat.mu.Unlock()
				t.Cleanup(func() { w.chat.mu.Lock(); w.chat.tr = nil; w.chat.mu.Unlock() })
				c.delivery = consoleDelivery{conversation: "chat-1", open: open}
				rows := c.deliveryRows(c.thread, boardVisual{theme: w.theme}, console.View{Cols: 140, Rows: 30, Keys: true}, 0)
				text := StripANSI(strings.Join(rows, "\n"))
				if tc.says == "" && strings.Contains(text, reached) || tc.says != "" && (strings.Count(text, reached) != 1 || !strings.Contains(text, tc.says)) {
					t.Errorf("the limit:\n%s", text)
				}
				if tc.limit == known && tc.says != "" && !strings.Contains(text, resetClock(until, time.Now())) {
					t.Errorf("no time of the reset:\n%s", text)
				}
				if !open {
					if !strings.Contains(text, tc.waiting) || strings.Contains(text, "text of") {
						t.Errorf("the closed list:\n%s", text)
					}
					return
				}
				for _, m := range tc.messages {
					want := "waits: text of " + string(m.ID)
					if m.Held {
						want = "held: text of " + string(m.ID)
					}
					if !strings.Contains(text, want) {
						t.Errorf("the list lacks %q:\n%s", want, text)
					}
				}
			})
		}
	}
}

//go:build linux

package tui

import (
	"context"
	"fmt"
	"testing"
	"time"

	"github.com/Zen1th53/marshal/internal/app/control"
	"github.com/Zen1th53/marshal/internal/chattransport"
	"github.com/Zen1th53/marshal/internal/model"
)

// arrivalHost lists one lost message until the owner has answered about it.
type arrivalHost struct {
	*journalHost
	answer string // "", "arrived" or "again"
	listed bool
	asked  bool
}

func (h *arrivalHost) SessionOperation(_ context.Context, c control.SessionCommand) (control.SessionReply, error) {
	h.mu.Lock()
	defer h.mu.Unlock()
	reply := control.SessionReply{RequestID: c.RequestID, State: control.Completed}
	switch c.Operation.(type) {
	case control.ListQueue:
		reply.Queue = &control.MessageQueue{}
		if h.answer == "" {
			h.listed = true
			reply.Queue.Messages = []control.QueuedMessage{{ID: "m-1", State: "uncertain"}}
		}
	case control.MessageArrived:
		h.asked = true
		if h.answer != "arrived" {
			return reply, fmt.Errorf("%w: the message was already settled", model.ErrConflict)
		}
	}
	return reply, nil
}

func TestRestoredDraftAfterTheOwnersAnswer(t *testing.T) {
	for _, c := range []struct {
		name, answer, edit, want string
		keys                     bool // the Board's keys are in use at the answer
	}{
		{"it arrived", "arrived", "", "", false},
		{"send again", "again", "", "lost words", false},
		{"arrived, draft edited", "arrived", "lost words, and more", "lost words, and more", false},
		{"arrived while the draft is parked", "arrived", "", "", true},
	} {
		t.Run(c.name, func(t *testing.T) {
			w, _, tr := boardWithNativeChat(t)
			h := &arrivalHost{journalHost: &journalHost{hub: control.NewHub("one", 32), epoch: "one"}}
			w.executionClient = h
			w.chat.mu.Lock()
			w.chat.tr = journalChat{tr}
			w.chat.mu.Unlock()
			w.uiEvents = make(chan func(), 8)
			w.composer.SetText("")
			// drain runs what was posted to the terminal loop until done.
			drain := func(done func() bool) {
				for end := time.Now().Add(10 * time.Second); !done(); {
					select {
					case fn := <-w.uiEvents:
						fn()
					case <-time.After(10 * time.Millisecond):
					}
					if time.Now().After(end) {
						t.Fatal("timed out")
					}
				}
			}
			locked := func(v *bool) func() bool {
				return func() bool { h.mu.Lock(); defer h.mu.Unlock(); return *v }
			}
			w.restoreStructuredTurn(chattransport.Turn{ID: "m-1", Text: "lost words", Owner: true}, "gone")
			drain(locked(&h.listed))
			if got := w.composer.Text(); got != "lost words" {
				t.Fatalf("restored draft %q", got)
			}
			if c.edit != "" {
				w.composer.SetText(c.edit)
			}
			var parked *consoleFocus
			if c.keys {
				// As the Console does on Tab.
				parked = &consoleFocus{keys: true, text: w.composer.Text()}
				w.palette.consoleStatus = &consoleStatus{focus: parked}
				w.composer.SetText("")
			}
			h.mu.Lock()
			h.answer = c.answer
			h.mu.Unlock()
			drain(locked(&h.asked))
			after := time.Now().Add(200 * time.Millisecond)
			drain(func() bool { return time.Now().After(after) })
			got := w.composer.Text()
			if parked != nil {
				got = parked.text
			}
			if got != c.want {
				t.Fatalf("draft %q, want %q", got, c.want)
			}
		})
	}
}

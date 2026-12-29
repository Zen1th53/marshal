package conversation

import (
	"errors"
	"testing"
	"time"

	"github.com/Zen1th53/marshal/internal/conversation/history"
)

// slowStore is a store in which the first save of a conversation waits for release, and then
// gives what it was released with.
func slowStore() (store Store, release chan error) {
	store, release = memoryStore(), make(chan error, 1)
	save, first := store.Save, true
	store.Save = func(r Record) error {
		if r.Kind == "conversation" && first {
			first = false
			if err := <-release; err != nil {
				return err
			}
		}
		return save(r)
	}
	return store, release
}

// A window has the conversation's id from the first event, before the message is saved. What
// it asks for then waits for that, and is not told that the conversation is gone.
func TestAskedBeforeTheMessageIsSaved(t *testing.T) {
	opened := func(h *Head, id string) error {
		c, err := h.Open(id)
		if err == nil && (len(c.Turns) != 1 || c.Turns[0].Text != "Plan a shop" || c.Turns[0].State != TurnRunning) {
			t.Errorf("opened: %+v", c)
		}
		return err
	}
	for name, ask := range map[string]func(h *Head, id string) error{
		"Open":      opened,
		"SetVoices": func(h *Head, id string) error { return h.SetVoices(id, Voice{Engine: "b"}, nil) },
		"Rename":    func(h *Head, id string) error { return h.Rename(id, "My shop") },
		"Pin":       func(h *Head, id string) error { return h.Pin(id, true) },
		"Copy":      func(h *Head, id string) error { _, err := h.Copy(id, ""); return err },
	} {
		for _, failure := range []error{nil, errors.New("The disk is full.")} {
			t.Run(name, func(t *testing.T) {
				s := newStage()
				store, release := slowStore()
				h := connected(Needs{Engine: s.Engine, Store: store})
				events := h.Take(t.Context(), Message{Engine: "a", Text: "Plan a shop"})
				first, _ := next(t, events)
				answer := make(chan error, 1)
				go func() { answer <- ask(h, first.Conversation) }()
				select {
				case err := <-answer:
					t.Errorf("answered before the message was saved: %v", err)
					answer <- err
				case <-time.After(50 * time.Millisecond):
				}
				release <- failure
				select {
				case err := <-answer:
					if failure == nil && err != nil {
						t.Errorf("after it was saved: %v", err)
					}
					if failure != nil && err != history.ErrUnknown {
						t.Errorf("nothing was saved, but the answer is: %v", err)
					}
				case <-time.After(10 * time.Second):
					t.Fatal("no answer came")
				}
				if failure == nil {
					s.ends <- Event{Kind: Finished}
				}
				rest(t, events)
				h.Close()
			})
		}
	}
}

package conversation

import (
	"encoding/json"

	"github.com/Zen1th53/marshal/internal/conversation/history"
)

// The errors of these functions are sentences the user can read.

// Conversations lists all conversations, the last used first.
func (h *Head) Conversations() ([]Summary, error) {
	all, err := h.book.List()
	return convert(all, summary), err
}

// Open returns one conversation with all its turns. A turn that is still
// running has the state TurnRunning and no reply yet.
func (h *Head) Open(conversation string) (Conversation, error) {
	h.mu.Lock()
	live := h.running[conversation]
	h.mu.Unlock()
	heading, bodies, err := h.book.Open(conversation)
	if err != nil {
		return Conversation{}, err
	}
	c := Conversation{Summary: summary(heading)}
	for _, body := range bodies {
		var t Turn
		if json.Unmarshal(body, &t) != nil {
			continue // one damaged turn does not hide the others
		}
		if live != nil && live.turn == t.ID && len(t.Reply) == 0 {
			t.State = TurnRunning
		}
		c.Turns = append(c.Turns, t)
	}
	return c, nil
}

// Find looks for a text, in any letter case, in titles, messages and replies.
func (h *Head) Find(text string) ([]Found, error) {
	found, err := h.book.Find(text)
	return convert(found, func(f history.Found) Found { return Found(f) }), err
}

// Rename gives a conversation another title.
func (h *Head) Rename(conversation, title string) error { return h.book.Rename(conversation, title) }

// Delete stops the conversation's running turn, closes its session and removes it.
func (h *Head) Delete(conversation string) error {
	h.mu.Lock()
	live := h.running[conversation]
	h.mu.Unlock()
	if live != nil {
		live.stop()
		<-live.done // it is saved once more before it ends
	}
	h.sessions.Drop(conversation)
	return h.book.Delete(conversation)
}

func summary(h history.Heading) Summary {
	return Summary{ID: h.ID, Title: h.Title, Last: h.Last}
}

package conversation

import (
	"encoding/json"

	"github.com/Zen1th53/marshal/internal/conversation/history"
)

// The errors of these functions are sentences the user can read.

// Conversations lists all conversations: the pinned ones, then the others, each
// the last used first.
func (h *Head) Conversations() ([]Summary, error) {
	all, err := h.book.List()
	return convert(all, h.summary), err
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
	c := Conversation{Summary: h.summary(heading)}
	for _, body := range bodies {
		var t Turn
		if json.Unmarshal(body, &t) != nil {
			continue // one damaged turn does not hide the others
		}
		if live != nil && live.turn == t.ID && (t.CutOff || t.SecondReply != nil && t.SecondReply.CutOff) {
			// Follow tells all that has come, so nothing of it stands here.
			t.State, t.CutOff, t.EndedByMarshal, t.Reply, t.Notes, t.Steps = TurnRunning, false, false, nil, nil, nil
			if r := t.SecondReply; r != nil {
				t.SecondReply = &SecondReply{State: TurnRunning, Facts: Facts{Engine: r.Facts.Engine, Model: r.Facts.Model, Sent: r.Facts.Sent}}
				t.Silent, t.Failure, t.Button, t.SignIn, t.Missing, t.Useless, t.Limited = nil, "", nil, nil, false, false, false
			}
		} else if t.CutOff || t.State == TurnStopped && t.Facts.Duration == 0 {
			// Saved before EndedByMarshal was there. A reply that came to an end, also by the
			// user's Stop, has a duration; without one Marshal was gone before the end.
			t.EndedByMarshal = true
		}
		if r := t.SecondReply; r != nil && r.CutOff && t.EndedByMarshal && !t.CutOff && t.State != TurnRunning {
			r.CutOff = false // settled before that was noted here too
		}
		c.Turns = append(c.Turns, t)
		c.GoesOn = Settings{Engine: t.Engine, Account: t.Account, Model: t.Model, Effort: t.Effort,
			PermissionMode: t.PermissionMode, ModeUnknown: t.ModeUnknown, FileChanges: t.FileChanges, Second: t.Second}
	}
	if len(c.Turns) > 0 {
		c.Before, c.Origin = c.Turns[0].Before, c.Turns[0].Origin
	}
	var with carried
	if len(heading.GoesOn) > 0 && json.Unmarshal(heading.GoesOn, &with) == nil {
		if with.Chosen != nil {
			c.GoesOn = with.Chosen.on(c.GoesOn)
		} else {
			c.GoesOn = with.Settings
			if len(c.Turns) == 0 {
				c.Before, c.Origin = with.Before, with.Origin
			}
		}
	}
	if n := len(c.Turns); n > 0 && c.Turns[n-1].secondCutOff() {
		if t, now := c.Turns[n-1], c.GoesOn.Second; now == nil || !t.Second.is(Message{Engine: now.Engine, Account: now.Account, Model: now.Model}) {
			t.SecondReply.CutOff = false // nobody is there to send it to again
		}
	}
	return c, nil
}

// secondCutOff reports whether only the reply of the second was cut off.
func (t Turn) secondCutOff() bool {
	return t.Second != nil && t.SecondReply != nil && t.SecondReply.CutOff && !t.CutOff && t.State != TurnRunning
}

// carried is what a copy keeps of the first conversation until something is said in it.
// In any other conversation it is only Chosen.
type carried struct {
	Settings
	Chosen *chosen `json:"chosen,omitempty"`
	Before []Said  `json:"before,omitempty"` // only in a copy without a turn
	Origin *Origin `json:"origin,omitempty"` // the same
}

// Find looks for a text, in any letter case, in titles, messages and replies.
func (h *Head) Find(text string) ([]Found, error) {
	found, err := h.book.Find(text)
	return convert(found, func(f history.Found) Found { return Found(f) }), err
}

// Rename gives a conversation another title.
func (h *Head) Rename(conversation, title string) error { return h.book.Rename(conversation, title) }

// Pin puts a conversation before the others in Conversations, or back among them.
func (h *Head) Pin(conversation string, pinned bool) error { return h.book.Pin(conversation, pinned) }

// Delete stops the conversation's running turn, closes its session and removes it.
func (h *Head) Delete(conversation string) error {
	if err := h.line.Drop(conversation); err != nil { // first, or the next one would go out
		return err
	}
	h.mu.Lock()
	live := h.running[conversation]
	h.mu.Unlock()
	if live != nil {
		live.stop()
		<-live.done // it is saved once more before it ends
	}
	h.sessions.Unprepare(conversation)
	h.sessions.Drop(conversation)
	h.seconds.Drop(conversation)
	return h.book.Delete(conversation)
}

func (h *Head) summary(of history.Heading) Summary {
	return Summary{ID: of.ID, Title: of.Title, Last: of.Last, Pinned: of.Pinned, Cleared: of.Cleared, Waiting: h.line.Count(of.ID)}
}

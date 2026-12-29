package conversation

import (
	"context"
	"encoding/json"
	"errors"

	"github.com/Zen1th53/marshal/internal/conversation/history"
)

var errDamagedTurn = errors.New("A saved message does not match this conversation.")

// Conversations lists all conversations: the pinned ones, then the others, each
// the last used first.
func (h *Head) Conversations() ([]Summary, error) {
	all, err := h.book.List()
	return convert(all, h.summary), err
}

// Remark adds one line below the latest message and its reply.
func (h *Head) Remark(conversation, text string) error {
	return h.book.Remark(conversation, text, h.board.Remark)
}

// Open returns one conversation with all its turns, as a window shows it. A turn that is
// still running has the state TurnRunning and no reply yet, also while its end is
// being saved; with any other state it no longer keeps the next message out. Turn.Withheld and Said.Withheld
// say what engines are not told any more, by the permission for the engine that the
// conversation goes on with. A conversation whose first message is just being saved is opened
// when that is done.
func (h *Head) Open(conversation string) (Conversation, error) {
	h.firstSaved(conversation)
	c, err := h.open(conversation)
	if err == nil {
		markWithheld(h.replay(c.GoesOn.Engine), &c)
	}
	return c, err
}

// open is Open without what engines are not told.
func (h *Head) open(conversation string) (Conversation, error) {
	live := h.runs(conversation)
	heading, bodies, err := h.book.Open(conversation)
	for now := h.runs(conversation); err == nil && now != live; now = h.runs(conversation) {
		live = now // a turn began or ended meanwhile, so what was read can be from before that
		heading, bodies, err = h.book.Open(conversation)
	}
	if err != nil {
		return Conversation{}, err
	}
	c := Conversation{Summary: h.summary(heading)}
	for n, body := range bodies {
		var t Turn
		if json.Unmarshal(body, &t) != nil {
			if h.needs.Tell != nil {
				h.needs.Tell("One saved message could not be read. The other messages are still available.")
			}
			continue
		}
		if t.ID != heading.Turns[n] {
			return Conversation{}, errDamagedTurn
		}
		if live != nil && live.turn == t.ID {
			// The end can be saved already, but the next message is not taken before the turn is
			// over. Follow tells all that has come, so nothing of it stands here.
			t.State, t.CutOff, t.EndedByMarshal, t.Reply, t.Notes, t.Steps = TurnRunning, false, false, nil, nil, nil
			t.Failure, t.Button, t.SignIn = "", nil, nil
			t.Missing, t.AccountGone, t.Useless, t.Limited, t.Held = false, false, false, false, false
			t.Facts = t.Facts.begun()
			if t.SecondReply != nil {
				t.SecondReply = &SecondReply{State: TurnRunning, Facts: t.SecondReply.Facts.begun()}
			}
		} else if t.CutOff || t.State == TurnStopped && t.Facts.Duration == 0 {
			// Saved before EndedByMarshal was there. A reply that came to an end, also by the
			// user's Stop, has a duration; without one Marshal was gone before the end.
			t.EndedByMarshal = true
		}
		if r := t.SecondReply; r != nil && r.CutOff && t.EndedByMarshal && !t.CutOff && t.State != TurnRunning {
			r.CutOff = false // settled before that was noted here too
		}
		t.After = heading.After[t.ID]
		c.Turns = append(c.Turns, t)
		c.GoesOn = t.settings()
	}
	if len(c.Turns) > 0 {
		c.Before, c.Origin = c.Turns[0].Before, c.Turns[0].Origin
	}
	with := carriedBy(heading)
	if len(heading.GoesOn) > 0 && with == nil {
		return Conversation{}, errDamagedTurn
	}
	c.GoesOn = with.on(c.GoesOn)
	if with != nil && with.Chosen == nil && len(c.Turns) == 0 {
		c.Before, c.Origin = with.Before, with.Origin
	}
	if n := len(c.Turns); n > 0 && c.Turns[n-1].secondCutOff() {
		if t, now := c.Turns[n-1], c.GoesOn.Second; now == nil || !t.Second.is(Message{Engine: now.Engine, Account: now.Account, Model: now.Model}) {
			t.SecondReply.CutOff = false // nobody is there to send it to again
		}
	}
	return c, nil
}

// firstSaved waits while the first message of a conversation is being saved. A window has the
// id from the first event of Take, which comes earlier, and would else be told that the
// conversation is no longer here. The caller may not hold choosing, and no turn may call it
// before it is saved itself: both would wait for each other.
func (h *Head) firstSaved(conversation string) {
	if live := h.runs(conversation); live != nil && h.book.Has(conversation) == history.ErrUnknown {
		<-live.ready // also when it could not be saved
	}
}

// runs returns the running turn of a conversation, or nil.
func (h *Head) runs(conversation string) *running {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.running[conversation]
}

// begun is what is known of a reply before its end.
func (f Facts) begun() Facts { return Facts{Engine: f.Engine, Model: f.Model, Sent: f.Sent} }

// GoesOn is Conversation.GoesOn. It reads only the last turn, so it is quick also in a long
// conversation.
func (h *Head) GoesOn(conversation string) (Settings, error) {
	heading, body, err := h.book.Last(conversation)
	if err != nil {
		return Settings{}, err
	}
	var t Turn
	if len(heading.Turns) > 0 && json.Unmarshal(body, &t) != nil { // the one before a damaged turn counts
		c, err := h.open(conversation)
		return c.GoesOn, err
	}
	if n := len(heading.Turns); n != 0 && t.ID != heading.Turns[n-1] {
		return Settings{}, errDamagedTurn
	}
	with := carriedBy(heading)
	if len(heading.GoesOn) > 0 && with == nil {
		return Settings{}, errDamagedTurn
	}
	return with.on(t.settings()), nil
}

// settings are what a turn was sent with.
func (t Turn) settings() Settings {
	return Settings{Engine: t.Engine, Account: t.Account, Model: t.Model, Effort: t.Effort,
		PermissionMode: t.PermissionMode, ModeUnknown: t.ModeUnknown, Second: t.Second}
}

// secondCutOff reports whether only the reply of the second was cut off.
func (t Turn) secondCutOff() bool {
	return t.Second != nil && t.SecondReply != nil && t.SecondReply.CutOff && !t.CutOff && t.State != TurnRunning && !t.discussed()
}

// carried is what a copy keeps of the first conversation until something is said in it.
// In any other conversation it is only Chosen.
type carried struct {
	Settings
	Chosen *chosen `json:"chosen,omitempty"`
	Before []Said  `json:"before,omitempty"` // only in a copy without a turn
	Origin *Origin `json:"origin,omitempty"` // the same
}

// carriedBy reads it from a conversation; nil when there is none.
func carriedBy(heading history.Heading) *carried {
	var with carried
	if len(heading.GoesOn) == 0 || json.Unmarshal(heading.GoesOn, &with) != nil || string(heading.GoesOn) == "null" {
		return nil
	}
	return &with
}

// on is what the conversation goes on with after a last turn that was sent with last.
func (c *carried) on(last Settings) Settings {
	switch {
	case c == nil:
		return last
	case c.Chosen != nil:
		return c.Chosen.on(last)
	}
	return c.Settings
}

// Find looks for a text, in any letter case, in titles, messages and replies.
func (h *Head) Find(ctx context.Context, text string) ([]Found, error) {
	found, err := h.book.Find(ctx, text)
	return convert(found, func(f history.Found) Found { return Found(f) }), err
}

// Rename gives a conversation another title.
func (h *Head) Rename(conversation, title string) error {
	h.firstSaved(conversation)
	return h.book.Rename(conversation, title)
}

// Pin puts a conversation before the others in Conversations, or back among them.
func (h *Head) Pin(conversation string, pinned bool) error {
	h.firstSaved(conversation)
	return h.book.Pin(conversation, pinned)
}

// Delete stops the conversation's running turn, closes its session and removes it.
func (h *Head) Delete(conversation string) error {
	h.mu.Lock()
	if h.deleting[conversation] {
		h.mu.Unlock()
		return errors.New("This conversation is already being deleted.")
	}
	if h.deleting == nil {
		h.deleting = map[string]bool{}
	}
	h.deleting[conversation] = true
	live := h.running[conversation]
	h.mu.Unlock()
	defer func() { h.mu.Lock(); delete(h.deleting, conversation); h.mu.Unlock() }()
	if err := h.line.Hold(conversation, true); err != nil {
		return err
	}
	if live != nil {
		live.stop()
		<-live.done // it is saved once more before it ends
	}
	h.sessions.Unprepare(conversation)
	h.sessions.Drop(conversation)
	h.closeSecond(conversation)
	if err := h.book.Delete(conversation); err != nil {
		return err
	}
	if err := h.line.Drop(conversation); err != nil {
		return errors.New("The conversation was deleted, but its waiting messages could not be removed.")
	}
	return nil
}

func (h *Head) summary(of history.Heading) Summary {
	return Summary{ID: of.ID, Title: of.Title, Last: of.Last, Pinned: of.Pinned, Waiting: h.line.Count(of.ID)}
}

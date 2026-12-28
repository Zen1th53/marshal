package conversation

import (
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/Zen1th53/marshal/internal/conversation/history"
)

// What the user does with an earlier message. The errors are sentences the user
// can read.

var errNotCut = errors.New("This message was sent again or left as it is already, perhaps in another window.")

// SendAgain sends the message of a turn with CutOff once more, before all that
// waits. The turn has to be the last one. The engine is told that it may have
// done a part already. Of two models only those get it whose reply was cut off.
func (h *Head) SendAgain(conversation, turn string) error {
	h.sending.Lock()
	defer h.sending.Unlock()
	t, err := h.cutOff(conversation, turn)
	if err != nil {
		return err
	}
	m := Message{Conversation: conversation, Sources: []string{t.ID}, Text: t.Text, Files: t.Files, About: t.About, AboutName: t.AboutName, Who: t.unanswered(), Discuss: t.Discuss}
	if m.Who == SeatSecond {
		m.Second = t.Second
	}
	if m.Who != SeatSecond { // otherwise the lead stays who it is now
		m.Engine, m.Account, m.Model, m.Effort, m.PermissionMode = t.Engine, t.Account, t.Model, t.Effort, t.PermissionMode
	}
	id, err := h.enqueue(m, true, written{Again: true, RetryOf: t.ID})
	if err != nil {
		return err
	}
	if err := h.settled(conversation, t, id); err != nil {
		_ = h.line.Remove(conversation, id)
		return err
	}
	_, err = h.send(conversation, id)
	return err
}

// Leave leaves the message of a turn with CutOff as it is; the window need not
// offer it any more. When it was settled before, in this window or in another one, there is
// nothing left to do and that is no error, so that a window which did not hear of it can
// take its question away.
func (h *Head) Leave(conversation, turn string) error {
	h.sending.Lock()
	defer h.sending.Unlock()
	t, err := h.cutOff(conversation, turn)
	if err == errNotCut && h.book.HasTurn(conversation, turn) {
		return nil
	}
	if err != nil {
		return err
	}
	return h.settled(conversation, t, "")
}

func (h *Head) cutOff(conversation, turn string) (Turn, error) {
	c, err := h.open(conversation)
	if err != nil {
		return Turn{}, err
	}
	if n := len(c.Turns); n > 0 && c.Turns[n-1].ID == turn {
		if t := c.Turns[n-1]; t.CutOff || t.secondCutOff() {
			return t, nil
		}
	}
	return Turn{}, errNotCut
}

func (h *Head) settled(conversation string, cut Turn, retry string) error {
	h.mu.Lock()
	defer h.mu.Unlock()
	err := h.changeLast(conversation, func(t *Turn) error {
		if t.ID != cut.ID {
			return errNotCut
		}
		t.Retry = retry
		t.EndedByMarshal, t.CutOff = t.EndedByMarshal || t.CutOff, false
		if t.SecondReply != nil {
			t.SecondReply.CutOff = false
		}
		return nil
	})
	if err == nil {
		h.board.Settled(conversation, cut.ID)
	}
	return err
}

// changeLast changes the last saved turn of a conversation. The caller holds h.mu,
// so that two changes do not undo each other.
func (h *Head) changeLast(conversation string, change func(*Turn) error) error {
	heading, body, err := h.book.Last(conversation)
	if err != nil {
		return err
	}
	var t Turn
	if json.Unmarshal(body, &t) != nil {
		return errNotCut
	}
	if n := len(heading.Turns); n == 0 || t.ID != heading.Turns[n-1] {
		return errDamagedTurn
	}
	if err := change(&t); err != nil {
		return err
	}
	return h.keep(conversation, t)
}

// Copied is a new conversation made from another one. After going back, Text and
// Files are the message at which the copy ends, for the message box.
type Copied struct {
	Summary
	Text  string
	Files []File
	// GoesOn is as in Conversation: the engine, model, effort and permission mode of
	// the first conversation as they are now, not as they were at the message at
	// which the copy ends.
	GoesOn Settings
}

// Copy makes a new conversation with everything said in another one, or, to go
// back, with what was said before a given turn. The first conversation stays as
// it is, and no file of the project is changed. The copy goes on with the engine,
// model, effort and permission mode the first one has now. A turn that still runs
// is not copied.
func (h *Head) Copy(conversation, before string) (Copied, error) {
	h.firstSaved(conversation)
	h.mu.Lock()
	running := ""
	if live := h.running[conversation]; live != nil {
		running = live.turn
	}
	h.mu.Unlock()
	var made Copied
	first, err := h.open(conversation)
	if err != nil {
		return made, err
	}
	with := carried{Settings: first.GoesOn}
	if len(first.Turns) == 0 || first.Turns[0].ID == before || first.Turns[0].ID == running { // it begins empty
		with.Before, with.Origin = first.Before, first.Origin
	}
	goesOn, err := json.Marshal(with)
	if err != nil {
		return made, err
	}
	made.GoesOn = first.GoesOn
	heading, err := h.book.Copy(conversation, newID(), before, time.Now(), goesOn, func(body []byte) []byte {
		var t Turn
		if json.Unmarshal(body, &t) != nil {
			return nil
		}
		if t.ID == before {
			made.Text, made.Files = t.Text, t.Files
		}
		if t.ID == running {
			return nil
		}
		t.EngineSession = "" // the engine would go on in the first conversation's session
		if t.SecondReply != nil {
			t.SecondReply.EngineSession, t.SecondReply.CutOff = "", false
		}
		t.EndedByMarshal, t.CutOff = t.EndedByMarshal || t.CutOff, false
		changed, err := json.Marshal(t)
		if err != nil {
			return nil
		}
		return changed
	})
	made.Summary = h.summary(heading)
	return made, err
}

// CopiedFrom returns the conversation that Copy made this one from, or "" when it
// is no copy or that cannot be read. Where that one was deleted, it is the one
// before it, so that asking again and again leads through all that are still there.
func (h *Head) CopiedFrom(conversation string) string { return h.book.CopiedFrom(conversation) }

// usualRoom is how many bytes the saved conversations of a project may take. Near it the
// oldest ones lose all but their last turn.
const usualRoom = 256 << 20

// makeRoom removes old text when the conversations take too much room, and names
// what it removed. Nothing is removed when nobody could be told.
func (h *Head) makeRoom() {
	if h.needs.Tell == nil || !h.making.TryLock() {
		return
	}
	defer h.making.Unlock()
	cleared, err := h.book.MakeRoom(h.room, func(id string) bool {
		h.mu.Lock()
		runs := h.running[id] != nil
		h.mu.Unlock()
		items, err := h.line.List(id)
		return runs || err != nil || len(items) > 0
	})
	if len(cleared) > 0 {
		h.needs.Tell(removed(cleared))
	}
	if err != nil {
		h.needs.Tell("Marshal could not make room in the saved conversations of this project.")
	}
}

func removed(cleared []history.Heading) string {
	const named = 3
	var names []string
	for _, c := range cleared[:min(named, len(cleared))] {
		names = append(names, `"`+c.Title+`"`)
	}
	if more := len(cleared) - named; more > 0 {
		names = append(names, fmt.Sprintf("%d more", more))
	}
	return "The saved conversations of this project took too much room, so Marshal removed all but the last message and reply of the oldest: " +
		strings.Join(names, ", ") + "."
}

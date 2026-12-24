package memory

import (
	"fmt"
	"time"

	"github.com/Zen1th53/marshal/internal/memory/recall"
)

const (
	toldKind = "memory-told"
	toldKey  = "choice"

	mostTalks = 8 // some of them may have nothing to tell
)

// Hidden says that the engine Reader is not told what the engine Author did. An
// empty Reader means that no engine is told.
type Hidden struct{ Reader, Author string }

// LastConversations returns excerpts of what was done in the last conversations,
// for the first message of a new engine session, in at most limit characters; ""
// when there is nothing to tell. The conversation that the session is for is left
// out, and so are those it was copied from: a user who goes back to an earlier
// message leaves what came after it. engine is the one that gets the text; when it
// is empty, what is hidden from any engine is left out.
func (h *Head) LastConversations(conversation, engine string, limit int) (string, error) {
	if h.book == nil {
		return "", errNotConnected
	}
	if h.needs.Conversations == nil {
		return "", nil
	}
	hidden, err := h.choice()
	if err != nil { // what the user forbade is not known
		return "", err
	}
	var own []string // empty when the conversation is not known
	if conversation != "" {
		own = append(own, conversation)
		if h.needs.CopiedFrom != nil {
			own = append(own, h.needs.CopiedFrom(conversation)...)
		}
	}
	found, unread := h.needs.Conversations(mostTalks + len(own))
	if unread != nil {
		unread = fmt.Errorf("the last conversations could not all be read: %w", unread)
	}
	var talks []recall.Talk
	for _, t := range found {
		talk := recall.Talk{ID: t.ID, Title: t.Title, Last: t.Last}
		for _, turn := range t.Turns {
			talk.Turns = append(talk.Turns, recall.TalkTurn(turn))
		}
		talks = append(talks, talk)
	}
	text, err := recall.Lately(talks, own, engine, hidden, limit)
	if err != nil {
		return "", err
	}
	return text, unread
}

// NotTold returns what the user hid. Nothing is hidden at first.
func (h *Head) NotTold() ([]Hidden, error) {
	if h.book == nil {
		return nil, errNotConnected
	}
	found, err := h.choice()
	if err != nil {
		return nil, err
	}
	all, err := found.All()
	var hidden []Hidden
	for _, one := range all {
		hidden = append(hidden, Hidden(one))
	}
	return hidden, err
}

// Tell carries out one click: whether what the engine author did is told to the
// engine reader, or to all with an empty reader. Telling all also ends what was
// hidden from single ones; and what is hidden from all stays hidden from each.
func (h *Head) Tell(reader, author string, told bool) error {
	if h.book == nil {
		return errNotConnected
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	now, err := h.choice()
	if err != nil {
		return err
	}
	next, err := now.With(recall.Hidden{Reader: reader, Author: author}, told)
	if err == nil {
		err = h.needs.Store.Put(Record{Kind: toldKind, Key: toldKey, Bytes: next, Time: time.Now().UTC()})
	}
	if err != nil {
		return fmt.Errorf("the choice could not be saved: %w", err)
	}
	return nil
}

func (h *Head) choice() (recall.Choice, error) {
	r, _, err := h.needs.Store.Get(toldKind, toldKey)
	if err != nil {
		return nil, fmt.Errorf("the choice of whose work is told could not be read: %w", err)
	}
	return recall.Choice(r.Bytes), nil
}

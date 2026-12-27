package memory

import (
	"errors"
	"slices"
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
	own := h.ownLine(conversation)
	found, unread := h.needs.Conversations(mostTalks + len(own))
	if unread != nil {
		unread = errors.New("the last conversations could not all be read")
	}
	policy, err := h.Replay()
	if err != nil {
		return "", err
	}
	var talks []recall.Talk
	for _, t := range found {
		talk := recall.Talk{ID: t.ID, Title: t.Title, Last: t.Last}
		// A title can combine fragments of several turns with no source IDs.
		if policy.Revision != "" {
			talk.Title = ""
		}
		for _, turn := range t.Turns {
			if !policy.Allow(turn.Sources, turn.Oldest, turn.Asked, turn.Answered) {
				continue
			}
			talk.Turns = append(talk.Turns, recall.TalkTurn{Engine: turn.Engine, Asked: turn.Asked, Answered: turn.Answered})
		}
		talks = append(talks, talk)
	}
	text, err := recall.Lately(talks, own, engine, hidden, limit)
	if err != nil {
		return "", err
	}
	return text, unread
}

// ownLine returns the conversation, the one it was copied from, the one that was
// copied from, and so on; nothing for an empty ID.
func (h *Head) ownLine(conversation string) []string {
	var line []string
	for id := conversation; id != "" && !slices.Contains(line, id); {
		line = append(line, id)
		if h.needs.CopiedFrom == nil {
			break
		}
		id = h.needs.CopiedFrom(id)
	}
	return line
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
	release, lockErr := h.beginChange()
	if lockErr != nil {
		return lockErr
	}
	defer release()

	now, err := h.choice()
	if err != nil {
		return err
	}
	next, err := now.With(recall.Hidden{Reader: reader, Author: author}, told)
	if err == nil {
		err = h.needs.Store.Put(Record{Kind: toldKind, Key: toldKey, Bytes: next, Time: time.Now().UTC()})
	}
	if err != nil {
		return errors.New("the choice could not be saved")
	}
	return nil
}

func (h *Head) choice() (recall.Choice, error) {
	r, found, err := h.needs.Store.Get(toldKind, toldKey)
	if err != nil || found && len(r.Bytes) == 0 {
		return nil, errors.New("the choice of whose work is told could not be read")
	}
	return recall.Choice(r.Bytes), nil
}

// ConversationFilter withholds unclassified text after any Forget.
// Get a fresh filter for each send, before shortening any text. On error
// omit all replay. Sharing choices still apply separately.
func (h *Head) ConversationFilter() (allow func(conversation, text string) bool, err error) {
	policy, err := h.Replay()
	if err != nil {
		return nil, err
	}
	return func(conversation, text string) bool { return policy.Revision == "" }, nil
}

// Replay applies to one send. A live or saved session may be reused only
// with the same Revision. Sharing choices still apply separately.
type Replay struct {
	Revision string
	Allow    func(sources []string, oldest time.Time, texts ...string) bool
}

// Replay reads the current permissions. On error omit history and start fresh.
func (h *Head) Replay() (Replay, error) {
	if h.book == nil {
		return Replay{}, errNotConnected
	}
	rules, err := h.book.Excluded()
	if err != nil {
		return Replay{}, err
	}
	return Replay{Revision: rules.Revision(), Allow: rules.Allows}, nil
}

package conversation

import (
	"fmt"

	"github.com/Zen1th53/marshal/internal/conversation/reply"
)

// earlier returns the turns of a conversation before the present one.
func (h *Head) earlier(conversation, turn string, isNew bool) ([]Turn, error) {
	if isNew {
		return nil, nil
	}
	c, err := h.Open(conversation)
	var all []Turn
	for _, t := range c.Turns {
		if t.ID != turn {
			all = append(all, t)
		}
	}
	return all, err
}

// said is what both sides said in the turns, for an engine session that does not
// know it.
func said(turns []Turn) []reply.Said {
	var all []reply.Said
	for _, t := range turns {
		all = append(all, convert(t.Before, toReplySaid)...)
		all = append(all, toSaid(t))
	}
	return all
}

// contextSize is how much the engine and the model of a message keep in mind, in
// tokens, as an earlier turn told it, or 0.
func contextSize(earlier []Turn, m Message) int {
	for n := len(earlier) - 1; n >= 0; n-- {
		if t := earlier[n]; t.Engine == m.Engine && t.Model == m.Model && t.Facts.ContextSize > 0 {
			return t.Facts.ContextSize
		}
	}
	return 0
}

// left is the engine that goes on no more.
type left struct {
	name    string // for the screen
	account bool   // only its account was left
}

// tookOver is the sentence where another engine or account takes over, or where
// one is not told everything. from is what was left in the middle of the turn.
func tookOver(from left, earlier []Turn, m Message, whole bool) string {
	if n := len(earlier); from.name == "" && n > 0 && earlier[n-1].Engine != "" {
		if last := earlier[n-1]; last.Engine != m.Engine || last.Account != m.Account {
			from = left{name: last.Facts.Engine, account: last.Engine == m.Engine}
		}
	}
	var line string
	switch {
	case from.name != "" && from.account:
		line = fmt.Sprintf("Another account of %s goes on here.", from.name)
	case from.name != "":
		line = fmt.Sprintf("Another engine goes on here after %s.", from.name)
	}
	if !whole {
		if line != "" {
			line += " "
		}
		line += shorterHistory
	}
	return line
}

func privacyNotice(count int) string {
	if count == 1 {
		return "Marshal left out 1 earlier message to protect your privacy."
	}
	return fmt.Sprintf("Marshal left out %d earlier messages to protect your privacy.", count)
}

const shorterHistory = "Marshal shortened the conversation to fit the engine’s limit."

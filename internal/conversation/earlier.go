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

// resumable is the engine's own session that knows everything said so far, or "".
// It belongs to one account.
func resumable(earlier []Turn, engine, account string) string {
	if n := len(earlier); n > 0 && earlier[n-1].Engine == engine && earlier[n-1].Account == account {
		return earlier[n-1].EngineSession
	}
	return ""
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
	told := "what was said so far"
	if !whole {
		told += ", without the middle, which is too long"
	}
	switch {
	case from.name != "" && from.account:
		return fmt.Sprintf("Another account of %s goes on here. The engine was told %s.", from.name, told)
	case from.name != "":
		return fmt.Sprintf("Another engine goes on here after %s. It was told %s.", from.name, told)
	case !whole:
		return "The engine was told anew " + told + "."
	}
	return ""
}

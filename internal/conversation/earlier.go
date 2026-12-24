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
func resumable(earlier []Turn, engine string) string {
	if n := len(earlier); n > 0 && earlier[n-1].Engine == engine {
		return earlier[n-1].EngineSession
	}
	return ""
}

// tookOver is the sentence where another engine takes over, or where one is not
// told everything. from is the engine that was left in the middle of the turn.
func tookOver(from string, earlier []Turn, engine string, whole bool) string {
	if n := len(earlier); from == "" && n > 0 && earlier[n-1].Engine != "" && earlier[n-1].Engine != engine {
		from = earlier[n-1].Facts.Engine
	}
	told := "what was said so far"
	if !whole {
		told += ", without the middle, which is too long"
	}
	switch {
	case from != "":
		return fmt.Sprintf("Another engine goes on here after %s. It was told %s.", from, told)
	case !whole:
		return "The engine was told anew " + told + "."
	}
	return ""
}

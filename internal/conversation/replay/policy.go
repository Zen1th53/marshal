package replay

import (
	"slices"
	"time"
)

// Policy is one engine's current permission to reuse history.
type Policy struct {
	// Revision is a persistent nonempty value that changes on every Forget
	// and whenever previously allowed context could become unsafe.
	Revision string
	// AllowText checks project context for forgotten wording without
	// requiring a turn. It never authorizes a session or a history turn.
	AllowText func(text string) bool
	// Allow considers all sources together before shortening either side.
	// Nil sources or a zero time indicate incomplete provenance.
	Allow func(sources []string, oldest time.Time, texts ...string) bool
}

// Check refuses uncertain history when permission is unavailable.
func (p Policy) Check(ids []string, oldest time.Time, user, answer string) bool {
	if len(ids) == 0 || slices.Contains(ids, "") {
		ids, oldest = nil, time.Time{}
	}
	return p.Revision != "" && p.Allow != nil && p.Allow(ids, oldest, user, answer)
}

// May checks one source without a reliable date.
func (p Policy) May(turn, user, answer string) bool {
	return p.Check([]string{turn}, time.Time{}, user, answer)
}

// Text checks a block without reliable turn boundaries.
func (p Policy) Text(text string) string {
	if text == "" || p.Revision == "" || p.Allow == nil {
		return ""
	}
	if p.AllowText != nil {
		if !p.AllowText(text) {
			return ""
		}
	} else if !p.May("", text, "") {
		return ""
	}
	return text
}

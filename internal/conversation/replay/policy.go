package replay

// Policy is one engine's current permission to reuse history.
type Policy struct {
	// Revision is a persistent nonempty value that changes on every Forget
	// and whenever previously allowed context could become unsafe.
	Revision string
	// Allow considers a whole turn before shortening. A blank turn means
	// unlinked material, which needs explicit clearance too.
	Allow func(turn, user, answer string) bool
}

// May refuses uncertain history when permission is unavailable.
func (p Policy) May(turn, user, answer string) bool {
	return p.Revision != "" && p.Allow != nil && p.Allow(turn, user, answer)
}

// Text checks a block without reliable turn boundaries.
func (p Policy) Text(text string) string {
	if text != "" && p.May("", text, "") {
		return text
	}
	return ""
}

// All requires permission for every source of derived text.
func (p Policy) All(sources []string, user, answer string) bool {
	for _, id := range sources {
		if !p.May(id, user, answer) {
			return false
		}
	}
	return true
}

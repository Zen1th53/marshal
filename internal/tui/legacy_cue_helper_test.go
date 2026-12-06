package tui

// legacyCueArgs is the opening cue an earlier Marshal version appended to a
// chat launch ("Hello."), in provider's argv form. No launch appends it any
// more; tests use it to prove that a saved launch of such a version is still
// read, compared and resumed correctly. A root argument is accepted and
// ignored: the cue never depended on it for these fixtures.
func legacyCueArgs(provider string, _ ...string) []string {
	return marshalCueArgs(provider, marshalKickoff)
}

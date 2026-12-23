package chattransport

// ClaudeShowsThinking reports whether a conversation with Claude Code asks for a
// readable summary of the thinking. It does not when the launch or the owner's
// own Claude Code settings already decide about thinking. A way to Claude Code
// other than this package's own one asks here, so that both do the same.
func ClaudeShowsThinking(s Session) bool {
	return claudeThinkingArgs(claudeThinkingFrom, s) != nil
}

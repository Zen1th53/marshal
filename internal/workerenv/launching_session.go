package workerenv

// LaunchingSessionVars names the variables of the terminal multiplexer and of
// the Claude Code session Marshal itself may have been started from. A process
// with a life of its own, the background host or the Marshal's chat, must not
// inherit them.
func LaunchingSessionVars() []string {
	return []string{"TMUX", "TMUX_PANE",
		"CLAUDECODE", "CLAUDE_CODE_CHILD_SESSION", "CLAUDE_CODE_SESSION_ID",
		"CLAUDE_CODE_SESSION_ATTENDED", "CLAUDE_CODE_CHILD_NOTES_DIR",
		"CLAUDE_CODE_MESSAGING_SOCKET", "CLAUDE_CODE_MESSAGING_TOKEN",
		"CLAUDE_CODE_BRIDGE_SESSION_ID", "CLAUDE_PID"}
}

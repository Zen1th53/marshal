package chattransport

import (
	"slices"
	"strings"
)

// ClaudePermissionTool is the MARSHAL MCP tool Claude Code calls, through
// --permission-prompt-tool, whenever a tool call needs a decision. Its answer
// comes from the Board inbox; Claude never shows a prompt of its own.
const ClaudePermissionTool = "mcp__marshal__marshal_permission_prompt"

// ClaudeRange is where the stream-json input and output,
// --include-partial-messages and --permission-prompt-tool contract starts.
// It has no upper end: a newer Claude Code is used, not refused for its
// version number.
var ClaudeRange = Range{Min: "2.0.0"}

// ClaudeShowsThinking reports whether a conversation with Claude Code asks for a
// readable summary of the thinking. It does not when the launch or the owner's
// own Claude Code settings already decide about thinking. A way to Claude Code
// other than this package's own one asks here, so that both do the same.
func ClaudeShowsThinking(s Session) bool {
	return claudeThinkingArgs(claudeThinkingFrom, s) != nil
}

// claudeThinkingFrom is the oldest version that is known to take the
// launch arguments below. An older one could refuse to start.
var claudeThinkingFrom = version{2, 1, 309}

// claudeThinkingArgs asks for a readable summary of the thinking, which Claude
// leaves out otherwise. A launch that already decides about thinking is left
// alone, and so is an owner whose own Claude Code settings do.
func claudeThinkingArgs(v version, s Session) []string {
	if v.less(claudeThinkingFrom) {
		return nil
	}
	for _, a := range s.Args {
		if strings.HasPrefix(a, "--thinking") || strings.HasPrefix(a, "--max-thinking-tokens") {
			return nil
		}
	}
	if slices.ContainsFunc(claudeThinkingVariables, func(name string) bool { return claudeEnvironment(s, name) }) || claudeSettingsLimitThinking(s) {
		return nil
	}
	return []string{"--thinking=adaptive", "--thinking-display=summarized"}
}

func claudeEnvironment(s Session, name string) bool {
	return slices.ContainsFunc(s.Env, func(e string) bool {
		value, ok := strings.CutPrefix(e, name+"=")
		return ok && value != ""
	})
}

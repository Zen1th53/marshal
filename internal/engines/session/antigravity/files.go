package antigravity

import (
	"path/filepath"
	"regexp"
	"strings"
)

// ToolCall is the name of the one tool with which Antigravity uses the tools of every
// server. Which server, which tool and with what stands in its input.
const ToolCall = "call_mcp_tool"

// Used reads the server, its tool and the arguments from the input of ToolCall.
func Used(input map[string]any) (server, tool string, arguments map[string]any) {
	server, _ = input["ServerName"].(string)
	tool, _ = input["ToolName"].(string)
	arguments, _ = input["Arguments"].(map[string]any)
	return server, tool, arguments
}

// home is the folder that Antigravity keeps for itself, in the home of the user.
const home = "/.gemini/antigravity-cli/"

func own(path string) (rest string, ok bool) {
	_, rest, ok = strings.Cut(filepath.Clean(path), home)
	return rest, ok
}

// WantsYes reports whether the file that a call writes is a plan that waits for a yes. It
// lies in a folder of Antigravity's own, and the answer ends after it.
func WantsYes(path string, input map[string]any) bool {
	about, _ := input["ArtifactMetadata"].(map[string]any)
	wants, _ := about["RequestFeedback"].(bool)
	_, ok := own(path)
	return ok && wants
}

// OwnFile is the title of a step that writes or reads a file which Antigravity keeps for
// itself, or "". Where such a file lies says nothing to the user.
func OwnFile(kind, path string) string {
	rest, ok := own(path)
	plan := strings.HasSuffix(rest, "plan.md")
	switch {
	case !ok:
	case kind == "edit" && plan:
		return "Write down the plan"
	case kind == "read" && plan:
		return "Read the plan"
	case kind == "edit":
		return "Write a note of its own"
	case kind == "read" && strings.HasPrefix(rest, "mcp/"):
		return "Read how a tool is used"
	case kind == "read":
		return "Read a note of its own"
	}
	return ""
}

var byTyping = regexp.MustCompile(`(?i)(^|[\s\x60(])/artifact\b|\b(reply|respond|answer|type|write|say|tell me|let me know)\b.*\b(approv\w*|proceed|confirm\w*|go ahead)\b`)

// ShownAnyway reports a sentence about a finished plan that says where its file lies or how
// a yes is typed. Marshal shows the plan itself, with buttons.
func ShownAnyway(sentence string) bool {
	return strings.Contains(sentence, home) || byTyping.MatchString(sentence)
}

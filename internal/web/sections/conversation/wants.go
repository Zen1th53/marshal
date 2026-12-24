package conversation

import "strings"

// planTool is the name under which an engine asks for the approval of its plan.
const planTool = "ExitPlanMode"

// wishes say what an engine wants when it only gives the name of its own tool.
var wishes = map[string]string{
	"EnterPlanMode": "begin with a plan", "ToolSearch": "look for a tool", "AskUserQuestion": "ask you a question",
	"TodoWrite": "write down its steps", "Terminal": "run a command", "Bash": "run a command", "BashOutput": "read what a command wrote",
	"KillShell": "stop a command", "KillBash": "stop a command", "WebSearch": "search the web", "WebFetch": "read a web page",
	"NotebookEdit": "change a notebook", "MultiEdit": "change a file", "Glob": "look for files", "Grep": "search in the files",
}

// wish says the first line of a question without the engine's own name of a tool.
func wish(first string) (string, bool) {
	who, what, asks := strings.Cut(strings.TrimSuffix(first, ":"), " wants to use ")
	if !asks {
		return "", false
	}
	if what == planTool {
		return who + " asks you to approve its plan", true
	}
	words, known := wishes[what]
	return who + " wants to " + words, known
}

// realModel names the model that stands behind an engine's entry for its default,
// where the engine says so in the first words about that entry. Empty: it does not,
// or id is no such entry.
func realModel(e Engine, id string) string {
	m := modelOf(e, id)
	if !strings.HasPrefix(strings.ToLower(m.Name), "default") {
		return ""
	}
	meant, _, _ := strings.Cut(m.Meaning, " · ")
	for _, other := range e.Models {
		if other.ID != m.ID && other.Name != "" && other.Name == strings.TrimSpace(meant) {
			return other.Name
		}
	}
	return ""
}

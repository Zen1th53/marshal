package claude

import (
	"encoding/json"
	"path/filepath"
	"regexp"
	"strings"
	"unicode"
)

// names say in plain words what the tools of Claude Code do that its adapter shows by
// their own names, or by a title that says less.
var names = map[string]string{
	"ToolSearch":           "Look for a tool that fits",
	"ExitPlanMode":         "Ask for a yes to the plan",
	"EnterPlanMode":        "Make a plan first",
	"TaskOutput":           "Read what a background task printed",
	"BashOutput":           "Read what a background task printed",
	"TaskStop":             "Stop a background task",
	"KillShell":            "Stop a background task",
	"Monitor":              "Watch a background task",
	"SendMessage":          "Write to a helper",
	"ListAgents":           "Look at the helpers",
	"NotebookEdit":         "Change a notebook",
	"ListMcpResourcesTool": "Look at what the tool servers offer",
	"ReadMcpResourceTool":  "Read something from a tool server",
	"SandboxNetworkAccess": "Reach the network",
	"EnterWorktree":        "Go to a separate copy of the project",
	"ExitWorktree":         "Leave the separate copy of the project",
	"ScheduleWakeup":       "Set a time to go on",
	"CronCreate":           "Plan something for later",
	"CronDelete":           "Cancel something planned for later",
	"CronList":             "Look at what is planned for later",
	"LSP":                  "Look something up in the code",
	"SlashCommand":         "Use one of its functions",
	"Bash":                 "Run a command",
	"PowerShell":           "Run a command",
	"Agent":                "Give a helper work",
	"Task":                 "Give a helper work",
}

// vague are the titles that the adapter gives before it knows more.
var vague = map[string]bool{"": true, "Terminal": true, "Task": true, "Approve Plan": true, "Exited Plan Mode": true}

// Plain is the title of the use of a tool without Claude Code's own name for the tool. A
// title that says something of its own stays.
func Plain(tool, title string) string {
	if strings.HasPrefix(tool, "mcp__") || tool == "" || title != tool && !vague[title] {
		return title
	}
	if name := names[tool]; name != "" {
		return name
	}
	return split(tool)
}

// split makes words of a name such as "WebBrowser".
func split(name string) string {
	var out []rune
	all := []rune(strings.ReplaceAll(name, "_", " "))
	for i, r := range all {
		if i > 0 && unicode.IsUpper(r) && unicode.IsLower(all[i-1]) {
			out = append(out, ' ')
		}
		if i > 0 && unicode.IsUpper(r) && i+1 < len(all) && unicode.IsLower(all[i+1]) {
			r = unicode.ToLower(r)
		}
		out = append(out, r)
	}
	return string(out)
}

// OwnPlan reports whether a file is one in which Claude Code keeps its plans.
func OwnPlan(env []string, path string) bool {
	values := variables(env)
	home := values["CLAUDE_CONFIG_DIR"]
	if home == "" {
		home = filepath.Join(values["HOME"], ".claude")
	}
	return filepath.IsAbs(home) && filepath.Dir(path) == filepath.Join(home, "plans") && filepath.Ext(path) == ".md"
}

var modelID = regexp.MustCompile(`^claude-([a-z]+)-([0-9]{1,2})(?:-([0-9]{1,2}))?(?:-[0-9]{8})?(?:\[[0-9a-z]+\])?$`)

// name is what people call a model: "Opus 5.6" for "claude-opus-5-6". It is "" for an ID
// of another form.
func name(id string) string {
	found := modelID.FindStringSubmatch(id)
	if found == nil {
		return ""
	}
	name := strings.ToUpper(found[1][:1]) + found[1][1:] + " " + found[2]
	if found[3] != "" {
		name += "." + found[3]
	}
	return name
}

// Answered reads from the _meta of a report about the context which model has answered.
func Answered(meta json.RawMessage) string {
	var in struct {
		Model string `json:"_claude/model"`
	}
	_ = json.Unmarshal(meta, &in)
	return name(in.Model)
}

// StandsFor is the name of the model behind the choice "default", which the adapter gives
// as its description. It is "" for every other choice.
func StandsFor(id, about string) string {
	if id != "default" {
		return ""
	}
	if strings.HasPrefix(about, "claude-") {
		return name(about)
	}
	if Family(about) == "" || strings.ContainsAny(about, "·\n") {
		return ""
	}
	return about
}

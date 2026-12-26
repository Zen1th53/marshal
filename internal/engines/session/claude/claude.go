package claude

import (
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"
)

const (
	Title = "Claude Code"
	// SignInPage explains how to sign in.
	SignInPage = "https://code.claude.com/docs/en/authentication"
	// Model is taken when the user chose none. Without a name Claude Code takes a
	// default of its own, which can be a model that only the user may choose.
	Model = "opus"
	// OwnWords is the end of the name of a form field for the user's own words.
	OwnWords = "_custom"
)

// Modes are the ID, name and description of each permission mode in the source of the
// adapter 0.119.2, in its order. They are shown until a session tells its own; the
// user's settings can take the last two away.
var Modes = [][3]string{
	{"default", "Manual", "Always ask before making changes"},
	{"acceptEdits", "Accept edits", "Automatically accept all file edits"},
	{"plan", "Plan", "Create a plan before making changes"},
	{"auto", "Auto", "Claude handles permission decisions"},
	{"bypassPermissions", "Bypass permissions", "Accepts all permissions"},
}

// UsualMode is the one that a session starts in when the user's settings name none.
const UsualMode = "auto"

// Free are the modes in which files are changed without asking.
var Free = []string{"acceptEdits", "auto", "bypassPermissions"}

// PlanTool asks whether a plan is all right. Its answers for good are the modes in
// which Claude Code can go on.
const PlanTool = "ExitPlanMode"

// Reads is the mode in which Claude Code does least. By itself it still runs commands there
// that can change files, so Advice takes the tools for that away.
const Reads = "plan"

var (
	// reading are the tools of a session that only advises. With ExitPlanMode it hands over
	// its plan, which is then its advice; ToolSearch finds the tools of Marshal's servers.
	reading = []string{"Read", "Glob", "Grep", "LSP", "WebFetch", "WebSearch", "TodoWrite", "ToolSearch", "ExitPlanMode"}
	// changing are the ones that write, run something or hand work on. They are named as
	// well, because a refusal counts more than whatever the user's settings allow.
	changing = []string{"Bash", "PowerShell", "Monitor", "REPL", "Edit", "Write", "NotebookEdit", "Agent", "Task", "Workflow", "Skill",
		"EnterWorktree", "ExitWorktree", "CronCreate", "RemoteTrigger"}
)

// Advice adds to what Meta returned that the session only advises. The user's own tool
// servers stay out, because his settings can allow their tools without a question.
func Advice(meta map[string]any) {
	options := meta["claudeCode"].(map[string]any)["options"].(map[string]any)
	options["tools"], options["disallowedTools"], options["strictMcpConfig"] = reading, changing, true
}

// Swaps says that another model than the chosen one can answer in a mode, or "".
func Swaps(mode, model string) string {
	if mode != Reads || Family(model) != "haiku" {
		return ""
	}
	return "In its mode Plan, Claude Code can answer with Sonnet although Haiku is chosen. It does so by itself."
}

// unsigned are settings with which Claude Code adds no line about itself to commits and
// pull requests. They count before the user's own files; only those of an organization
// count more. Versions before 2.1.281 do not take a plain false for attribution.
var unsigned = map[string]any{"attribution": map[string]any{"commit": "", "pr": "", "sessionUrl": false}}

// Meta are the settings of a session that the adapter hands to Claude Code.
func Meta(model, effort string) map[string]any {
	options := map[string]any{"model": model, "settings": unsigned}
	if effort != "" {
		options["effort"] = effort
	}
	return map[string]any{"claudeCode": map[string]any{"options": options}}
}

func variables(env []string) map[string]string {
	values := map[string]string{}
	for _, entry := range env {
		name, value, _ := strings.Cut(entry, "=")
		values[name] = value
	}
	return values
}

// settingsFiles are the user's settings in the order in which they count for
// Claude Code.
func settingsFiles(env map[string]string, folder string) []string {
	return []string{
		filepath.Join(folder, ".claude", "settings.local.json"), filepath.Join(folder, ".claude", "settings.json"), filepath.Join(home(env), "settings.json"),
	}
}

// home is the folder in which Claude Code keeps what belongs to the user.
func home(env map[string]string) string {
	if set := env["CLAUDE_CONFIG_DIR"]; set != "" {
		return set
	}
	return filepath.Join(env["HOME"], ".claude")
}

// Env is the environment of the adapter: without the services of the claude.ai
// account, whose tools cost tokens in every conversation, and with thinking that
// can be read, unless the user decided something else about it.
func Env(env []string, folder string) []string {
	const services, display = "ENABLE_CLAUDEAI_MCP_SERVERS", "CLAUDE_CODE_THINKING_DISPLAY"
	values := variables(env)
	env = slices.DeleteFunc(slices.Clone(env), func(entry string) bool { return strings.HasPrefix(entry, services+"=") })
	env = append(env, services+"=false")
	if values[display] == "" && thinks(values, folder) {
		env = append(env, display+"=summarized")
	}
	return env
}

// Services brings the services of the claude.ai account back into an environment that
// Env has made.
func Services(env []string) []string {
	return append(slices.Clone(env), "ENABLE_CLAUDEAI_MCP_SERVERS=true")
}

// Helpers are the tools with which Claude Code gives work to a helper of its own.
var Helpers = []string{"Agent", "Task"}

// thinks reports whether the user left thinking as it is.
func thinks(env map[string]string, folder string) bool {
	limits := []string{"MAX_THINKING_TOKENS", "CLAUDE_CODE_DISABLE_THINKING", "CLAUDE_CODE_DISABLE_ADAPTIVE_THINKING"}
	for _, name := range limits {
		if env[name] != "" {
			return false
		}
	}
	for _, path := range settingsFiles(env, folder) {
		var file struct {
			Always *bool          `json:"alwaysThinkingEnabled"`
			Env    map[string]any `json:"env"`
		}
		data, err := os.ReadFile(path)
		if err != nil || json.Unmarshal(data, &file) != nil {
			continue
		}
		for _, name := range limits {
			if file.Env[name] != nil {
				return false
			}
		}
		if file.Always != nil {
			return *file.Always
		}
	}
	return true
}

// Family is the kind of a model. The adapter answers with its own name for a
// model, "opus" for "claude-opus-5", so whole names cannot be compared.
func Family(model string) string {
	model = strings.ToLower(model)
	for _, family := range []string{"fable", "opus", "sonnet", "haiku"} {
		if strings.Contains(model, family) {
			return family
		}
	}
	return ""
}

// Reserved reports a model that is never taken unless the user chose it.
func Reserved(model string) bool { return Family(model) == "fable" }

// Call reads from the _meta of an update the real name of the tool, and the call
// of the helper that uses it, if one does.
func Call(meta json.RawMessage) (tool, helper string) {
	var in struct {
		Claude struct {
			Tool   string `json:"toolName"`
			Parent string `json:"parentToolUseId"`
		} `json:"claudeCode"`
	}
	_ = json.Unmarshal(meta, &in)
	return in.Claude.Tool, in.Claude.Parent
}

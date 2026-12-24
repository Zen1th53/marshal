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
	// asks is the mode of every session: Claude Code asks for what no rule decides,
	// and Marshal answers. Its adapter would start in one where a model decides.
	asks = "default"
	// Model is taken when the user chose none. Without a name Claude Code takes a
	// default of its own, which can be a model that only the user may choose.
	Model = "opus"
	// OwnWords is the end of the name of a form field for the user's own words.
	OwnWords = "_custom"
)

// UserDecides reports a mode in which Claude Code asks its client.
func UserDecides(mode string, _ bool) bool { return mode == asks || mode == "plan" }

// Meta are the settings of a session that the adapter hands to Claude Code. Nothing
// that the user once allowed goes on without a question to Marshal. Without askFirst
// Marshal says yes by itself, so there every command is asked for, also one that
// only reads.
func Meta(model, effort string, env []string, folder string, askFirst bool) map[string]any {
	rules := askRules(env, folder)
	for _, tool := range []string{"Bash", "PowerShell"} {
		if !askFirst && !slices.Contains(rules, tool) {
			rules = append(rules, tool)
		}
	}
	settings := map[string]any{
		"permissions": map[string]any{"deny": rootRules(), "ask": rules},
		"sandbox":     map[string]any{"autoAllowBashIfSandboxed": false},
	}
	options := map[string]any{
		"model": model,
		// Takes the mode that asks nobody out of the list.
		"allowDangerouslySkipPermissions": false,
		"settings":                        settings,
	}
	if effort != "" {
		options["effort"] = effort
	}
	return map[string]any{"claudeCode": map[string]any{"options": options}}
}

// rootRules keep Claude Code from running a command as root, also where the
// user's own settings would allow it.
func rootRules() (rules []string) {
	for _, name := range []string{"sudo", "doas", "sudoedit", "su", "pkexec", "run0"} {
		for _, folder := range []string{"", "/usr/bin/", "/bin/", "/usr/local/bin/", "/opt/homebrew/bin/", "/run/wrappers/bin/"} {
			rules = append(rules, "Bash("+folder+name+":*)")
		}
	}
	return rules
}

// askRules are what Claude Code asks about although a rule of the user's allows
// it, because a rule to ask counts more: every tool that changes files, and
// everything else that the user's settings allow. Commands that only read stay
// free where no rule names them.
func askRules(env []string, folder string) []string {
	rules := []string{"Edit", "Write", "NotebookEdit"}
	for _, file := range settingsFiles(variables(env), folder) {
		data, err := os.ReadFile(file)
		if err != nil {
			continue
		}
		var settings struct {
			Permissions struct {
				Allow []string `json:"allow"`
			} `json:"permissions"`
		}
		if json.Unmarshal(data, &settings) != nil { // it may allow anything
			settings.Permissions.Allow = []string{"Bash", "PowerShell"}
		}
		for _, rule := range settings.Permissions.Allow {
			tool, _, _ := strings.Cut(rule, "(")
			if !slices.Contains([]string{"Read", "Glob", "Grep", "WebFetch", "WebSearch"}, tool) && !slices.Contains(rules, rule) {
				rules = append(rules, rule)
			}
		}
	}
	return rules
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
	home := env["CLAUDE_CONFIG_DIR"]
	if home == "" {
		home = filepath.Join(env["HOME"], ".claude")
	}
	return []string{
		filepath.Join(folder, ".claude", "settings.local.json"), filepath.Join(folder, ".claude", "settings.json"), filepath.Join(home, "settings.json"),
	}
}

// Env is the environment of the adapter: without the services of the claude.ai
// account, whose tools cost tokens in every conversation, and with thinking that
// can be read, unless the user decided something else about it. mode is the one
// of the session.
func Env(env []string, folder string, _ bool) (out []string, mode, problem string) {
	const services, display = "ENABLE_CLAUDEAI_MCP_SERVERS", "CLAUDE_CODE_THINKING_DISPLAY"
	values := variables(env)
	env = slices.DeleteFunc(slices.Clone(env), func(entry string) bool { return strings.HasPrefix(entry, services+"=") })
	env = append(env, services+"=false")
	if values[display] == "" && thinks(values, folder) {
		env = append(env, display+"=summarized")
	}
	return env, asks, ""
}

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

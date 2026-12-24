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
	// asks is the mode in which Claude Code asks the user for what its own rules
	// do not decide. Its adapter would start in one where a model decides.
	asks = "default"
	// Model is taken when the user chose none. Without a name Claude Code takes a
	// default of its own, which can be a model that only the user may choose.
	Model = "opus"
	// OwnWords is the end of the name of a form field for the user's own words.
	OwnWords = "_custom"
)

// Meta are the settings of a session that the adapter hands to Claude Code.
func Meta(model, effort string) map[string]any {
	options := map[string]any{
		"model": model,
		// Takes the mode that asks nobody out of the list.
		"allowDangerouslySkipPermissions": false,
		"settings":                        map[string]any{"permissions": map[string]any{"deny": rootRules()}},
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

// Env is the environment of the adapter: without the services of the claude.ai
// account, whose tools cost tokens in every conversation, and with thinking that
// can be read, unless the user decided something else about it. mode is the one
// of the session.
func Env(env []string, folder string) (out []string, mode, problem string) {
	const services, display = "ENABLE_CLAUDEAI_MCP_SERVERS", "CLAUDE_CODE_THINKING_DISPLAY"
	values := map[string]string{}
	env = slices.DeleteFunc(slices.Clone(env), func(entry string) bool {
		name, value, _ := strings.Cut(entry, "=")
		values[name] = value
		return name == services
	})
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
	home := env["CLAUDE_CONFIG_DIR"]
	if home == "" {
		home = filepath.Join(env["HOME"], ".claude")
	}
	// In the order in which they count for Claude Code.
	for _, path := range []string{
		filepath.Join(folder, ".claude", "settings.local.json"), filepath.Join(folder, ".claude", "settings.json"), filepath.Join(home, "settings.json"),
	} {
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

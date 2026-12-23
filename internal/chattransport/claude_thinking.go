package chattransport

import (
	"encoding/json"
	"os"
	"path/filepath"
	"runtime"
	"strings"
)

var claudeThinkingVariables = []string{"MAX_THINKING_TOKENS", "CLAUDE_CODE_DISABLE_THINKING", "CLAUDE_CODE_DISABLE_ADAPTIVE_THINKING"}

// claudeSettingsLimitThinking reports whether the owner turned thinking off in
// Claude Code's own settings, or gave it a limit there. The launch arguments
// would overrule both. The files are read in Claude's order and only read; one
// that cannot be read decides nothing.
func claudeSettingsLimitThinking(s Session) bool {
	var always *bool
	for _, path := range claudeSettingsFiles(s) {
		data, err := os.ReadFile(path)
		if err != nil {
			continue
		}
		var file struct {
			Always *bool          `json:"alwaysThinkingEnabled"`
			Env    map[string]any `json:"env"`
		}
		if json.Unmarshal(data, &file) != nil {
			continue
		}
		for _, name := range claudeThinkingVariables {
			if value, ok := file.Env[name]; ok && value != nil && value != "" {
				return true
			}
		}
		if always == nil {
			always = file.Always
		}
	}
	return always != nil && !*always
}

// claudeSettingsFiles are the files that hold Claude Code's settings for this
// launch, the one that wins first.
func claudeSettingsFiles(s Session) []string {
	managed := "/etc/claude-code/managed-settings.json"
	if runtime.GOOS == "darwin" {
		managed = "/Library/Application Support/ClaudeCode/managed-settings.json"
	}
	files := []string{managed}
	if s.Dir != "" {
		files = append(files, filepath.Join(s.Dir, ".claude", "settings.local.json"), filepath.Join(s.Dir, ".claude", "settings.json"))
	}
	if home := claudeHome(s); home != "" {
		files = append(files, filepath.Join(home, "settings.json"))
	}
	return files
}

// claudeHome is Claude Code's own folder for this launch, or empty.
func claudeHome(s Session) string {
	env := s.Env
	if env == nil {
		env = os.Environ() // the process inherits it
	}
	home, user := "", ""
	for _, e := range env { // the last one counts, as for the process
		if value, ok := strings.CutPrefix(e, "CLAUDE_CONFIG_DIR="); ok {
			home = value
		} else if value, ok := strings.CutPrefix(e, "HOME="); ok {
			user = value
		}
	}
	if home == "" && user != "" {
		home = filepath.Join(user, ".claude")
	}
	return home
}

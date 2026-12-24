package codex

import (
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
)

const (
	Title = "Codex"
	// Mode is the one in which Codex works in the folder and asks the user for
	// anything more. In the first mode of its adapter a model answers.
	Mode = "workspace-write"
	// OwnWords is the end of the name of a form field for the user's own words.
	OwnWords = "_note"
	// Asks stands over every form with questions of Codex itself.
	Asks = "Codex needs your input to continue."
)

// UserDecides reports a mode in which the user approves what Codex does.
func UserDecides(mode string) bool { return mode == Mode || mode == "read-only" }

// Env is the environment of the adapter, which takes Codex's settings from it. A
// variable of the user's own could choose another mode or program.
func Env(env []string, folder string) []string {
	home, user := "", ""
	env = slices.DeleteFunc(slices.Clone(env), func(entry string) bool {
		name, value, _ := strings.Cut(entry, "=")
		switch name {
		case "CODEX_HOME":
			home = value
		case "HOME":
			user = value
		}
		return slices.Contains([]string{"CODEX_CONFIG", "INITIAL_AGENT_MODE", "MODEL_PROVIDER", "DEFAULT_AUTH_REQUEST", "CODEX_ACP_EXTERNAL_SANDBOX", "CODEX_PATH"}, name)
	})
	if home == "" {
		home = filepath.Join(user, ".codex")
	}
	config := map[string]any{"approval_policy": "on-request", "approvals_reviewer": "user", "sandbox_mode": Mode}
	// The adapter trusts by itself a folder about which nothing is recorded, and
	// the folder's own settings for Codex would then be read unasked.
	text, _ := os.ReadFile(filepath.Join(home, "config.toml"))
	if !decided(string(text), folder) {
		projects := map[string]any{}
		for _, name := range spellings(folder) {
			projects[name] = map[string]string{"trust_level": "untrusted"}
		}
		config["projects"] = projects
	}
	settings, err := json.Marshal(config)
	if err != nil {
		return env // only text is in it
	}
	return append(env, "CODEX_CONFIG="+string(settings), "INITIAL_AGENT_MODE="+Mode)
}

// decided reports whether Codex's settings hold a decision about trust in the
// folder or in the repository it lies in.
func decided(config, folder string) bool {
	places := spellings(folder)
	for at := folder; ; at = filepath.Dir(at) {
		if _, err := os.Lstat(filepath.Join(at, ".git")); err == nil {
			places = append(places, spellings(at)...)
			break
		}
		if at == filepath.Dir(at) {
			break
		}
	}
	inside := false
	for _, line := range strings.Split(config, "\n") {
		line = strings.TrimSpace(line)
		if table, ok := strings.CutPrefix(line, "["); ok {
			table = strings.TrimSpace(table)
			inside = slices.ContainsFunc(places, func(place string) bool {
				return strings.HasPrefix(table, "projects."+strconv.Quote(place)+"]") || strings.HasPrefix(table, "projects.'"+place+"']")
			})
			continue
		}
		if name, _, ok := strings.Cut(line, "="); inside && ok && strings.TrimSpace(name) == "trust_level" {
			return true
		}
	}
	return false
}

// spellings are the folder as it was named and without links.
func spellings(folder string) []string {
	if real, err := filepath.EvalSymlinks(folder); err == nil && real != folder {
		return []string{folder, real}
	}
	return []string{folder}
}

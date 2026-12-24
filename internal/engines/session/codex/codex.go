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
	// SignInPage explains how to sign in.
	SignInPage = "https://developers.openai.com/codex/auth"
	// OwnWords is the end of the name of a form field for the user's own words.
	OwnWords = "_note"
	// Asks stands over every form with questions of Codex itself.
	Asks = "Codex needs your input to continue."
	// Abort is the ID of the no that ends Codex's turn. For the change of a file its
	// adapter offers no other one.
	Abort = "cancel"
)

// The modes in which Codex asks a person and not a model.
const (
	writes = "workspace-write" // Codex works in the folder; its sandbox lets it write only there and in the caches
	reads  = "read-only"       // here it can change nothing without a yes
	// asksAll is the mode in which Codex asks before every change of a file and every
	// command, also an ordinary one. Its adapter sends Codex the approval policy
	// "untrusted" with it, which Codex takes from its client but no longer from its
	// settings. Codex has no sandbox of its own then: only the yes stands before a
	// command. So it is taken only where that yes is the user's. The adapter offers it
	// when hostVariable is "true".
	asksAll      = "external-sandbox"
	hostVariable = "CODEX_ACP_EXTERNAL_SANDBOX"
)

// UserDecides reports a mode in which Codex asks its client. With askFirst only the
// one that asks before everything is good enough.
func UserDecides(mode string, askFirst bool) bool {
	if askFirst {
		return mode == asksAll
	}
	return mode == writes || mode == reads
}

// Careful reports a mode that only a user's own setting leads to, and in which the
// user is asked although the order does not say so.
func Careful(mode string) bool { return mode == reads }

// Env is the environment of the adapter, which takes Codex's settings from it,
// and the mode of the session. A variable of the user's own could choose another
// mode or program. problem is a sentence when the user's settings are stricter
// than the adapter can be.
func Env(env []string, folder string, askFirst bool) (out []string, mode, problem string) {
	values := map[string]string{}
	env = slices.DeleteFunc(slices.Clone(env), func(entry string) bool {
		name, value, _ := strings.Cut(entry, "=")
		values[name] = value
		return slices.Contains([]string{"CODEX_CONFIG", "INITIAL_AGENT_MODE", "MODEL_PROVIDER", "DEFAULT_AUTH_REQUEST", hostVariable, "CODEX_PATH"}, name)
	})
	home := values["CODEX_HOME"]
	if home == "" {
		home = filepath.Join(values["HOME"], ".codex")
	}
	data, _ := os.ReadFile(filepath.Join(home, "config.toml"))
	text := string(data)
	if setting(text, "approval_policy") == "untrusted" || setting(text, "default_permissions") != "" {
		return nil, "", "Your own Codex settings are stricter than its adapter can keep to, so Marshal did not start Codex."
	}
	mode, sandbox := writes, writes
	switch {
	case askFirst:
		mode, sandbox = asksAll, reads // nothing can be changed before the mode is chosen
	case setting(text, "sandbox_mode") == reads:
		mode, sandbox = reads, reads
	}
	config := map[string]any{"approval_policy": "on-request", "approvals_reviewer": "user", "sandbox_mode": sandbox}
	if mode == writes {
		// This list stands instead of the user's own, so it holds that one too.
		if roots := append(ownRoots(text), caches(values, folder)...); len(roots) > 0 {
			config["sandbox_workspace_write"] = map[string]any{"writable_roots": roots}
		}
	}
	// The adapter trusts by itself a folder about which nothing is recorded, and
	// the folder's own settings for Codex would then be read unasked.
	if !decided(text, folder) {
		projects := map[string]any{}
		for _, name := range spellings(folder) {
			projects[name] = map[string]string{"trust_level": "untrusted"}
		}
		config["projects"] = projects
	}
	settings, err := json.Marshal(config)
	if err != nil {
		return nil, "", "Marshal could not prepare the settings for Codex." // only text is in it
	}
	env = append(env, "CODEX_CONFIG="+string(settings), "INITIAL_AGENT_MODE="+mode)
	if askFirst {
		env = append(env, hostVariable+"=true")
	}
	return env, mode, ""
}

// setting is a text in Codex's settings that belongs to no table, or "".
func setting(config, name string) string {
	for _, line := range strings.Split(config, "\n") {
		line = strings.TrimSpace(line)
		if strings.HasPrefix(line, "[") {
			return "" // the tables begin
		}
		key, value, ok := strings.Cut(line, "=")
		if !ok || strings.Trim(strings.TrimSpace(key), `"'`) != name {
			continue
		}
		value = strings.TrimSpace(value)
		if value == "" {
			return ""
		}
		if quote := value[:1]; quote == `"` || quote == "'" {
			value, _, _ = strings.Cut(value[1:], quote)
			return value
		}
		return value
	}
	return ""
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

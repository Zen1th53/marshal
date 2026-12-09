package tui

import (
	"errors"
	"fmt"

	"github.com/Zen1th53/marshal/internal/settingscatalog"
)

// providerHomeEnv is the provider homes a launched Marshal chat (the
// planner) is given explicitly, as NAME=value: the control centre's own
// CODEX_HOME, CLAUDE_CONFIG_DIR and HOME. The chat's shell therefore sees
// the Codex home in use (the one MARSHAL was started with, the owner's
// codex-home choice, or the home MARSHAL moved to), not the tmux server's.
// An unset variable is left out.
func providerHomeEnv(getenv func(string) string) []string {
	var env []string
	for _, key := range []string{"CODEX_HOME", "CLAUDE_CONFIG_DIR", "HOME"} {
		if value := getenv(key); value != "" {
			env = append(env, key+"="+value)
		}
	}
	return env
}

// codexAccountName is the Codex account in use as the Board names it: the
// home's label ("~/.codex-5"). The label comes from usage.CodexHomes, which
// never gives an absolute path and half-masks an e-mail in a directory
// name; anything else that reaches here is not shown.
func codexAccountName(label string) string {
	label = cleanBoard(label)
	if label == "" || label[0] == '/' {
		return ""
	}
	return label
}

// codexHomeSettingReply puts a saved codex-home choice in use now and says
// which home MARSHAL uses.
func (w *Workspace) codexHomeSettingReply(value string) string {
	if w.polling == nil {
		return fmt.Sprintf("%s set to %s for the next launch.", settingscatalog.CodexHomeKey, value)
	}
	label, err := w.polling.UseCodexHome(value)
	if err != nil {
		// Saved and valid, but listed after this MARSHAL started reading.
		return fmt.Sprintf("%s set to %s; it is used from the next start of MARSHAL.", settingscatalog.CodexHomeKey, value)
	}
	w.requestRepaint()
	return fmt.Sprintf("%s set to %s. MARSHAL now uses the Codex account %s for the Codex limit and for Codex workers and the Codex planner started from now on; the ones already running keep theirs.", settingscatalog.CodexHomeKey, value, label)
}

// errCodexHomeOwnerOnly refuses a Codex account change that is not the
// owner's own.
var errCodexHomeOwnerOnly = errors.New(settingscatalog.CodexHomeKey + " is the owner's choice: /marshal settings " + settingscatalog.CodexHomeKey + " <home>")

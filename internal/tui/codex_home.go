package tui

import (
	"context"
	"errors"
	"fmt"
	"os"
	"slices"
	"strings"
	"time"

	providerspec "github.com/Zen1th53/marshal/internal/adapter/provider"
	"github.com/Zen1th53/marshal/internal/app"
	"github.com/Zen1th53/marshal/internal/settingscatalog"
)

// providerHomeEnv is the provider homes a launched Marshal chat (the
// planner) is given explicitly, as NAME=value: the control centre's own
// CODEX_HOME, CLAUDE_CONFIG_DIR and HOME. The chat's shell therefore sees
// the Codex home in use (the one MARSHAL was started with, the owner's
// codex-home choice, or the home MARSHAL moved to), not the tmux server's.
// Explicitly clear an inherited Codex home when the default is in use.
func providerHomeEnv(getenv func(string) string) []string {
	var env []string
	for _, key := range []string{"CODEX_HOME", "CLAUDE_CONFIG_DIR", "HOME"} {
		if value := getenv(key); value != "" || key == "CODEX_HOME" {
			env = append(env, key+"="+value)
		}
	}
	return env
}

// codexAccountName is the Codex account in use as the Board names it: the
// home's label ("~/.codex-5"). The label comes from usage.CodexHomes, which
// never gives an absolute path and redacts an e-mail in a directory
// name; anything else that reaches here is not shown.
func codexAccountName(label string) string {
	label = cleanBoard(label)
	if label == "" || label[0] == '/' || strings.Contains(label, "@") {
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
	return codexHomeInUseReply(value, label)
}

func codexHomeInUseReply(value, label string) string {
	return fmt.Sprintf("%s set to %s. MARSHAL now uses the Codex account %s for the Codex limit and for Codex workers and the Codex planner started from now on; the ones already running keep theirs.", settingscatalog.CodexHomeKey, value, label)
}

// errCodexHomeOwnerOnly refuses a Codex account change that is not the
// owner's own.
var errCodexHomeOwnerOnly = errors.New(settingscatalog.CodexHomeKey + " is the owner's choice: /marshal settings " + settingscatalog.CodexHomeKey + " <home>")

type codexAccountClient interface {
	OperatorCodexAccount(context.Context, string) (app.OperatorCodexState, error)
}

func (w *Workspace) readHostCodexAccount(ctx context.Context, label string) (app.OperatorCodexState, error) {
	w.hostCodexMu.Lock()
	defer w.hostCodexMu.Unlock()
	ctx, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	state, err := w.hostCodexAccount.OperatorCodexAccount(ctx, label)
	if err == nil {
		err = os.Setenv("CODEX_HOME", state.Home)
	}
	if err == nil {
		w.storeUsage(state.Quotas)
		if note := state.LastSwitch; note.ID != "" && note.ID != w.hostCodexNotice {
			w.hostCodexNotice = note.ID
			w.RecordActivity(note.Text)
		}
	}
	return state, err
}

func (w *Workspace) observeHostCodexAccount(ctx context.Context) {
	tick := time.NewTicker(2 * time.Second)
	defer tick.Stop()
	for ctx.Err() == nil {
		_, _ = w.readHostCodexAccount(ctx, "")
		select {
		case <-ctx.Done():
			return
		case <-tick.C:
		}
	}
}

// plannerCodexHome resolves the selected account once for this launch.
func (w *Workspace) plannerCodexHome(ctx context.Context, provider, root string) (string, error) {
	if canonicalNeutralProvider(provider) != "codex" {
		return "", nil
	}
	home := os.Getenv("CODEX_HOME")
	if w.hostCodexAccount != nil {
		state, err := w.readHostCodexAccount(ctx, "")
		if err != nil {
			return "", err
		}
		home = state.Home
	}
	return codexHomeIn(root, home)
}

func codexHomeIn(root, home string) (string, error) {
	return providerspec.Must("codex").StateDirIn(func(string) string { return home }, root)
}

func plannerCodexEnv(env []string, home string) []string {
	if home == "" {
		return env
	}
	env = slices.DeleteFunc(slices.Clone(env), func(entry string) bool {
		return strings.HasPrefix(entry, "CODEX_HOME=")
	})
	return append(env, "CODEX_HOME="+home)
}

func codexHomeFromEnv(root string, env []string) string {
	for i := len(env) - 1; i >= 0; i-- {
		if value, ok := strings.CutPrefix(env[i], "CODEX_HOME="); ok {
			home, _ := codexHomeIn(root, value)
			return home
		}
	}
	return ""
}

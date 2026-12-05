//go:build governed

package tui

import (
	"context"
	"errors"
	"runtime"

	"github.com/Zen1th53/marshal/internal/tmux"
)

func (w *Workspace) restoreRecoveredChatMCP(ctx context.Context, root string, a *activeTmuxAgent, saved chatBinding) error {
	if runtime.GOOS == "darwin" && a.provider == "codex" && codexConfigOverrides(saved.Args, "default_permissions") {
		if saved.Provider != a.provider || saved.Project != tmux.ProjectHash(root) ||
			saved.TmuxSession != w.tmuxSession || saved.PaneID != a.paneID {
			return errChatMCPBindingMismatch
		}
		if saved.SessionID == "" {
			return errors.New("the exact provider conversation ID has not been captured; automatic resume is unsafe")
		}
		return w.respawnMarshalChat(ctx, a, root, false)
	}
	return nil
}

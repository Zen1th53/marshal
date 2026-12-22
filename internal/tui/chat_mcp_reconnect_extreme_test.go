//go:build linux && !governed

package tui

import (
	"testing"

	"github.com/Zen1th53/marshal/internal/tmux"
)

func TestChatMCPRecoveryRefusesForeignBinding(t *testing.T) {
	for _, mismatch := range []string{"project", "session", "pane", "provider"} {
		t.Run(mismatch, func(t *testing.T) {
			w := recoveryChatWorkspace(t)
			root := w.providerRoot()
			a := &activeTmuxAgent{provider: "codex", paneID: "%1", sessionID: "exact"}
			saved := chatBinding{Provider: "codex", Project: tmux.ProjectHash(root), TmuxSession: w.tmuxSession, PaneID: "%1", SessionID: "exact"}
			switch mismatch {
			case "project":
				saved.Project = "other-project"
			case "session":
				saved.TmuxSession = "other-session"
			case "pane":
				saved.PaneID = "%2"
			case "provider":
				saved.Provider = "claude"
			}
			if err := w.restoreRecoveredChatMCP(t.Context(), root, a, saved); err == nil {
				t.Fatal("foreign binding was accepted")
			}
			if w.proposalLaunchID() != "" {
				t.Fatal("foreign chat received MCP authority")
			}
		})
	}
}

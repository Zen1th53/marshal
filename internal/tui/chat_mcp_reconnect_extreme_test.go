//go:build linux && !governed

package tui

import (
	"os"
	"strings"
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

func TestChatMCPRuntimeRestartFailureIsVisible(t *testing.T) {
	w := recoveryChatWorkspace(t)
	root := w.providerRoot()
	win := tmux.ChatWindowName(root)
	if err := tmux.NewWindow(t.Context(), w.tmuxSession, win, root, nil, []string{"codex"}); err != nil {
		t.Fatal(err)
	}
	if err := saveChatBinding(root, chatBinding{Provider: "codex", Binary: "codex", Args: confinedChatArgs(t, w, "codex", root)}); err != nil {
		t.Fatal(err)
	}
	if err := saveAgentRecord(root, w.tmuxSession, &activeTmuxAgent{id: "marshal-chat", role: "marshal-chat", provider: "codex", paneID: "%1", window: win, pid: 101}); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(w.closeProposalMCP)
	w.recoverSurvivingWorkers(w.providerRoot())
	note, err := os.ReadFile(inboxPath(w.providerRoot(), "marshal"))
	if err != nil || !strings.Contains(string(note), "/exit") || !strings.Contains(string(note), "/marshal chat") {
		t.Fatalf("missing chat repair note: %s %v", note, err)
	}
	w.mu.Lock()
	output := w.state.LastOutput
	w.mu.Unlock()
	if !strings.Contains(output, "MCP") || !strings.Contains(output, "/marshal chat") {
		t.Fatalf("silent recovery failure: %s", output)
	}
	if w.proposalLaunchID() != "" {
		t.Fatal("unknown conversation received authority")
	}
	if _, err := w.marshalChat(t.Context()); err == nil || !strings.Contains(err.Error(), "/exit") {
		t.Fatalf("startup or explicit reopen bypassed the recovery refusal: %v", err)
	}
}

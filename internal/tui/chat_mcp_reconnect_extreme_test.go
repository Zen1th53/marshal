//go:build linux && !governed

package tui

import (
	"encoding/json"
	"os"
	"strings"
	"testing"

	"github.com/Zen1th53/marshal/internal/proposalmcp"
	"github.com/Zen1th53/marshal/internal/tmux"
)

// Simulate /quit without terminating the provider pane, then start a workspace
// with no volatile launch leases, as a newly installed TUI binary would do.
func restartedChatWorkspace(t *testing.T, old *Workspace) *Workspace {
	t.Helper()
	// The existing fake tmux's display-message PID is a placeholder; retain
	// the PID from its pane inventory, as recovery's anti-reuse fence expects.
	panes, err := tmux.ListPanes(t.Context(), old.tmuxSession)
	if err != nil {
		t.Fatal(err)
	}
	old.tmuxMu.Lock()
	for _, p := range panes {
		if a := old.tmuxActiveWins["marshal-chat"]; a != nil && a.paneID == p.PaneID {
			a.pid = p.PID
			if err := old.saveChatBindingForAgent(old.providerRoot(), a); err != nil {
				t.Fatal(err)
			}
		}
	}
	old.tmuxMu.Unlock()
	stopRecoveryDraftWatcher(old)
	old.closeProposalMCP()
	old.tmuxMu.Lock()
	for _, a := range old.tmuxActiveWins {
		a.cancel()
	}
	old.tmuxMu.Unlock()
	old.tmuxMonitors.Wait()
	w := NewWorkspace(old.store, old.projectID, "SESSION-new-runtime")
	w.runtime, w.workDir = old.runtime, old.workDir
	w.tmuxSession, w.tmuxPath = old.tmuxSession, old.tmuxPath
	w.tmuxMarshalWin, w.tmuxMarshalWinID = old.tmuxMarshalWin, old.tmuxMarshalWinID
	w.tmuxActiveWins = make(map[string]*activeTmuxAgent)
	cleanupTmuxWorkspace(t, w)
	t.Cleanup(w.closeProposalMCP)
	return w
}

func TestChatMCPRuntimeRestartResumesExactConversation(t *testing.T) {
	for _, provider := range []string{"codex", "claude"} {
		t.Run(provider, func(t *testing.T) {
			old := recoveryChatWorkspace(t)
			marshalSwitchEnvironment(t)
			// Since v0.9.13/v0.9.14 the planner needs a checked strong model
			// and a confirmed sign-in (checked harness profiles).
			stubRoleModels(t, old, "codex", "claude")
			root := old.providerRoot()
			if err := saveDefaultProvider(root, provider); err != nil {
				t.Fatal(err)
			}
			if err := old.startMarshalChat(t.Context(), root); err != nil {
				t.Fatal(err)
			}
			if err := old.captureChatConversation(root, "exact-conversation", "", nil); err != nil {
				t.Fatal(err)
			}
			a := old.tmuxActiveWins["marshal-chat"]
			oldLaunch := old.proposalLaunchID()
			oldPath := nativeMCPChildConfigPath(t, provider, a.args, a.env, a.briefingDir)
			cfg, err := proposalmcp.LoadConfig(oldPath)
			if err != nil {
				t.Fatal(err)
			}
			oldChild := memoryChildWithConfigPath(t, root, oldPath)
			statusCall(t, oldChild)
			w := restartedChatWorkspace(t, old)
			oldChild.call(t, "marshal_proposal_submit", map[string]any{"submission_id": "stale", "proposal": map[string]string{"action": "setting", "key": "rework-limit", "value": "3"}}, false)
			w.recoverSurvivingWorkers(root)
			w.tmuxMu.Lock()
			a = copyAgentLocked(w.tmuxActiveWins["marshal-chat"])
			w.tmuxMu.Unlock()
			if a == nil || a.briefingDir == nil {
				t.Fatal("surviving chat MCP binding was not restored")
			}
			if a.sessionID != "exact-conversation" || !strings.Contains(strings.Join(a.args, " "), "exact-conversation") {
				t.Fatalf("conversation lost: %+v", a)
			}
			binding := loadChatBinding(root)
			if binding.MCPLaunchID == "" || binding.MCPLaunchID != w.proposalLaunchID() || binding.MCPLaunchID == oldLaunch {
				t.Fatalf("runtime launch was not durably rebound: %+v", binding)
			}
			path := nativeMCPChildConfigPath(t, provider, a.args, a.env, a.briefingDir)
			fresh, err := proposalmcp.LoadConfig(path)
			if err != nil {
				t.Fatal(err)
			}
			if cfg.Endpoint == fresh.Endpoint || cfg.Capability == fresh.Capability {
				t.Fatal("stale authority reused")
			}
			child := memoryChildWithConfigPath(t, root, path)
			// v0.9.2 ("Limits that only tighten"): an unchanged or tightened
			// setting applies at once; raising the rework limit waits for
			// the owner's Inbox answer, so it is what stays admitted.
			raw := child.call(t, "marshal_proposal_submit", map[string]any{"submission_id": "reconnected", "proposal": map[string]string{"action": "setting", "key": "rework-limit", "value": "3"}}, true)
			var receipt proposalMCPReceipt
			if err := json.Unmarshal([]byte(raw), &receipt); err != nil {
				t.Fatal(err)
			}
			if receipt.State != "admitted" {
				t.Fatalf("reconnected proposal: %+v", receipt)
			}
			batch := w.permissions.queue.Take(false)
			if len(batch) != 1 || batch[0].SourceLaunch != w.proposalLaunchID() {
				t.Fatalf("lost owner gating: %+v", batch)
			}
			if w.routeBuildPermission(t.Context(), batch[0]) {
				t.Fatal("the Marshal's route settled a raise only the owner may answer")
			}
			if err := w.decidePermission(t.Context(), batch[0], true, "operator inbox; action=a"); err != nil {
				t.Fatalf("reconnected proposal cannot use the owner's authority pipeline: %v", err)
			}
			first := w.proposalLaunchID()
			w.recoverSurvivingWorkers(root)
			if w.proposalLaunchID() != first {
				t.Fatal("repeated recovery restarted a healthy chat")
			}
		})
	}
}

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

// statusCall calls marshal_status through c. Since v0.8.16 the status reply
// is the summary, the current task states and the JSON (three items).
func statusCall(t *testing.T, c *memoryTestChild) {
	t.Helper()
	if err := c.in.Encode(map[string]any{"jsonrpc": "2.0", "id": 1, "method": "tools/call", "params": map[string]any{"name": "marshal_status", "arguments": map[string]any{}}}); err != nil {
		t.Fatal(err)
	}
	if !c.scanner.Scan() {
		t.Fatalf("child response missing: %v %s", c.scanner.Err(), c.stderr.String())
	}
	var resp struct {
		Error *struct {
			Message string `json:"message"`
		} `json:"error"`
		Result struct {
			Content []struct {
				Text string `json:"text"`
			} `json:"content"`
		} `json:"result"`
	}
	if err := json.Unmarshal(c.scanner.Bytes(), &resp); err != nil {
		t.Fatal(err)
	}
	content := resp.Result.Content
	if resp.Error != nil || len(content) == 0 || len(content) > 3 || !strings.HasPrefix(content[len(content)-1].Text, "{") ||
		len(content) == 3 && !strings.HasPrefix(content[1].Text, "Task states now: ") {
		t.Fatalf("status response=%s", c.scanner.Bytes())
	}
}

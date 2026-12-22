//go:build linux && !governed

package tui

import (
	"context"
	"encoding/json"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/Zen1th53/marshal/internal/board/vm"
	"github.com/Zen1th53/marshal/internal/permission"
	"github.com/Zen1th53/marshal/internal/proposalmcp"
)

func decideMCP(cfg proposalmcp.Config, submission, id string) (proposalMCPReceipt, error) {
	raw := `{"submission_id":"` + submission + `","proposal":{"action":"decide","id":"` + id + `","allow":true,"reason":"ok"}}`
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	out, err := proposalmcp.Call(ctx, cfg, "submit", json.RawMessage(raw))
	var r proposalMCPReceipt
	if err == nil {
		err = json.Unmarshal(out, &r)
	}
	return r, err
}

func configFromEnv(t *testing.T, env []string) proposalmcp.Config {
	t.Helper()
	for _, e := range env {
		if path, ok := strings.CutPrefix(e, "MARSHAL_PROPOSAL_MCP_CONFIG="); ok {
			cfg, err := proposalmcp.LoadConfig(path)
			if err != nil {
				t.Fatal(err)
			}
			return cfg
		}
	}
	t.Fatal("no proposal MCP config")
	return proposalmcp.Config{}
}

// After the Board restarts the Marshal chat, the resumed conversation (a new
// lease, same role) answers the open request it was sent before the restart
// and keeps its pending submissions; the old lease and a lease the Board
// never bound answer nothing.
func TestRestartedMarshalChatRebindsOpenRequests(t *testing.T) {
	marshalDecidesReads(t)
	w, old, oldCfg := liveMCPFixture(t)
	req := permission.Request{Kind: "read", Object: t.TempDir(), Scope: "session", Reason: "inspect"}
	p := &buildPendingDecision{request: req, provider: "codex", launchID: old.id, deadline: time.Now().Add(time.Minute), window: time.Minute, text: "Decision request"}
	p.markDelivered(time.Now())
	w.permissions.build.pending = map[string]*buildPendingDecision{"open-before-restart": p}
	setting := submitMCP(t, oldCfg, `{"submission_id":"carried","proposal":{"action":"setting","key":"rework-limit","value":"3"}}`)
	if setting.State != "admitted" {
		t.Fatalf("setting: %+v", setting)
	}

	// The Board restarts the chat in place: the old lease retires, a new
	// one is minted and bound to the same marshal-chat window.
	a := w.tmuxActiveWins["marshal-chat"]
	w.retireProposalMCPForResume(a)
	w.chatRestarted()
	newCfg := bindWorkspaceMCP(t, w)
	live := w.proposalMCP.active
	if live == nil || live.id == old.id {
		t.Fatal("no new lease")
	}

	if _, err := decideMCP(oldCfg, "stale", "open-before-restart"); err == nil {
		t.Fatal("the retired chat answered")
	}
	_, foreignEnv, foreignDir, err := w.prepareProposalMCP(t.Context(), "codex", w.runtime.ProjectRoot(), nil, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(foreignDir.remove)
	if _, err := decideMCP(configFromEnv(t, foreignEnv), "foreign", "open-before-restart"); err == nil {
		t.Fatal("a lease the Board never bound answered")
	}

	w.permissions.mu.Lock()
	delivered, launch := p.delivered, p.launchID
	w.permissions.mu.Unlock()
	if delivered || launch != live.id {
		t.Fatalf("open request not rebound for one re-send: delivered=%v launch=%q", delivered, launch)
	}
	r, err := decideMCP(newCfg, "answer", "open-before-restart")
	if err != nil || r.State != "answer_accepted" {
		t.Fatalf("restarted chat refused: %+v %v", r, err)
	}

	// The carried submission is the new chat's: its receipt and its
	// application go through the live lease.
	stored, err := w.store.MCPProposal(t.Context(), w.projectID, setting.OccurrenceID)
	if err != nil || stored.Launch != live.id || stored.Owner != live.owner || stored.State != "admitted" {
		t.Fatalf("submission not carried: %+v %v", stored, err)
	}
	out, err := proposalmcp.Call(t.Context(), newCfg, "receipt", json.RawMessage(`{"submission_id":"carried"}`))
	if err != nil {
		t.Fatal(err)
	}
	var receipt proposalMCPReceipt
	if json.Unmarshal(out, &receipt) != nil || receipt.OccurrenceID != setting.OccurrenceID {
		t.Fatalf("receipt in the restarted chat: %s", out)
	}
	w.runPermissionQueue(t.Context())
	items := w.boardInbox()
	if len(items) != 1 || items[0].Request.SourceOccurrence != setting.OccurrenceID || items[0].Request.SourceLaunch != live.id || !items[0].Request.IsSettingRaise() {
		t.Fatalf("raise did not reach its owner on the new launch: %+v", items)
	}
	confirmOwnerRequest(t, w, 'a', "/marshal settings rework-limit 3")
	settings, err := w.store.GetMarshalSettings(t.Context(), w.projectID)
	if err != nil || settings.Value.ReworkLimit != 3 {
		t.Fatalf("carried submission not applied: %+v %v", settings, err)
	}

	openQuietChat(w, "codex")
	var b vm.Board
	w.collectV2Chat(&b)
	if !b.Chat.Bound || b.Chat.Restarts != 1 || b.Chat.Resent != 1 || b.Chat.ReboundAt.IsZero() || !b.Marshal.ChatBound {
		t.Fatalf("chat state: %+v", b.Chat)
	}
}

// A request whose delivery waited past its original deadline is still open
// once delivered: its answer window starts at delivery.
func TestLateDeliveredRequestStillAnswerable(t *testing.T) {
	marshalDecidesReads(t)
	w, l, cfg := liveMCPFixture(t)
	req := permission.Request{Kind: "read", Object: t.TempDir(), Scope: "session", Reason: "inspect"}
	registered := time.Now().Add(-10 * time.Minute)
	p := &buildPendingDecision{request: req, provider: "claude", paneID: nativeChatPane, launchID: l.id, deadline: registered.Add(time.Minute), window: time.Minute, text: "Decision request"}
	w.permissions.build.pending = map[string]*buildPendingDecision{"late": p}

	// Still undelivered past its deadline: polling keeps it open.
	if !w.routeBuildPermission(t.Context(), req) {
		t.Fatal("not routed")
	}
	w.permissions.mu.Lock()
	kept := w.permissions.build.pending["late"] == p && time.Now().Before(p.deadline)
	w.permissions.mu.Unlock()
	if !kept {
		t.Fatal("undelivered request expired before it reached the chat")
	}

	// Delivered now, long after it was raised.
	w.permissions.mu.Lock()
	p.deadline = registered.Add(time.Minute)
	p.markDelivered(time.Now())
	w.permissions.mu.Unlock()
	if r, err := decideMCP(cfg, "late-answer", "late"); err != nil || r.State != "answer_accepted" {
		t.Fatalf("late-delivered request refused: %+v %v", r, err)
	}

	// A bound review deadline is never moved.
	bound := &buildPendingDecision{bound: true, window: time.Minute, deadline: registered}
	bound.markDelivered(time.Now())
	if !bound.deadline.Equal(registered) {
		t.Fatal("bound deadline moved")
	}
}

// Quitting Marshal while the chat's submission waits for the owner (an
// architecture revision to Accept) keeps it: the next start's chat takes it
// over, so the same revision is offered again. It used to expire with the
// quit ("launch revoked") and the owner was never asked again.
func TestQuitKeepsMarshalChatSubmissionsForNextStart(t *testing.T) {
	marshalDecidesReads(t)
	w, old, oldCfg := liveMCPFixture(t)
	waiting := submitMCP(t, oldCfg, `{"submission_id":"waits-for-owner","proposal":{"action":"setting","key":"rework-limit","value":"3"}}`)
	if waiting.State != "admitted" {
		t.Fatalf("submission: %+v", waiting)
	}
	w.closeProposalMCP()
	stored, err := w.store.MCPProposal(t.Context(), w.projectID, waiting.OccurrenceID)
	if err != nil || stored.State != "admitted" || stored.Launch != old.id {
		t.Fatalf("quit expired the open submission: %+v %v", stored, err)
	}
	if _, err := decideMCP(oldCfg, "after-quit", "x"); err == nil {
		t.Fatal("the quit chat's lease still answers")
	}

	// The next start: a new Board process on the same project.
	next := NewWorkspace(w.store, w.projectID, "SESSION-after-quit")
	next.workDir = w.workDir
	next.AttachRuntime(w.runtime, w.projectIdentity)
	next.tmuxSession = w.tmuxSession
	t.Cleanup(next.Close)
	next.recoverMarshalProposals()
	if stored, err = next.store.MCPProposal(t.Context(), next.projectID, waiting.OccurrenceID); err != nil || stored.State != "admitted" {
		t.Fatalf("start-up recovery expired the kept submission: %+v %v", stored, err)
	}
	next.tmuxActiveWins = map[string]*activeTmuxAgent{"marshal-chat": {id: "marshal-chat", provider: old.provider, paneID: "%43", sessionID: "native-session"}}
	bindWorkspaceMCP(t, next)
	live := next.proposalMCP.active
	if live == nil || live.id == old.id {
		t.Fatal("no lease for the resumed chat")
	}
	stored, err = next.store.MCPProposal(t.Context(), next.projectID, waiting.OccurrenceID)
	if err != nil || stored.State != "admitted" || stored.Launch != live.id || stored.Owner != live.owner {
		t.Fatalf("submission not carried to the resumed chat: %+v %v", stored, err)
	}
	if _, err := os.Stat(next.chatPredecessorPath()); !os.IsNotExist(err) {
		t.Fatalf("kept lease record not consumed: %v", err)
	}
}

// The quit keeps the chat lease the moment the owner confirms it: the chat
// window can end (and revoke its lease) before the broker shuts down, and
// the Board's proposal sweep can run in between. Neither may expire the
// revision the Marshal just proposed (v0.7.5 Django trial: rev 3 expired as
// "launch revoked" 4 s into the quit and never came back).
func TestQuitKeepsTheRevisionWhenTheChatEndsFirst(t *testing.T) {
	marshalDecidesReads(t)
	w, old, oldCfg := liveMCPFixture(t)
	waiting := submitMCP(t, oldCfg, `{"submission_id":"revision-waits","proposal":{"action":"setting","key":"rework-limit","value":"3"}}`)
	if waiting.State != "admitted" {
		t.Fatalf("submission: %+v", waiting)
	}
	w.requestExit()
	w.revokeProposalLease(old) // the chat window ended first
	w.staleProposalMCP(waiting.OccurrenceID)
	w.closeProposalMCP()
	stored, err := w.store.MCPProposal(t.Context(), w.projectID, waiting.OccurrenceID)
	if err != nil || stored.State != "admitted" {
		t.Fatalf("the quit expired the proposed revision: %+v %v", stored, err)
	}
	if _, err := os.Stat(w.chatPredecessorPath()); err != nil {
		t.Fatalf("the quit did not keep the chat for the next start: %v", err)
	}
}

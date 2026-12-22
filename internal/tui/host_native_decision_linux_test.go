//go:build !governed && linux

package tui

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"testing"

	"github.com/Zen1th53/marshal/internal/app"
	"github.com/Zen1th53/marshal/internal/app/control"
	"github.com/Zen1th53/marshal/internal/chattransport"
)

func TestHostReadProposalBoardUsesHostDelivery(t *testing.T) {
	w, root, dir, tr := nativeChatLaunchFixture(t)
	host, err := app.NewExecutionHost(w.runtime)
	if err != nil {
		t.Fatal(err)
	}
	defer host.Shutdown(context.Background())
	w.AttachExecutionHost(host)
	_, _, dir, err = w.prepareProposalMCP(t.Context(), "claude", root, nil, nil, dir)
	if err != nil {
		t.Fatal(err)
	}
	tr.session.SessionID = "native-session"
	w.attachNativeChat(tr, root, dir, nil, nil, nil, "", false, "claude")
	w.activateNativeProposalMCP(dir)
	lease := w.proposalMCP.active
	path := t.TempDir()
	raw, _ := json.Marshal(map[string]any{"submission_id": "board-read", "proposal": map[string]string{"action": "read", "path": path}})
	if _, err := w.handleProposalMCP(t.Context(), lease, "submit", raw); err != nil {
		t.Fatal(err)
	}
	pending := host.PendingPermissions()
	if len(pending) != 1 {
		t.Fatalf("pending requests: %+v", pending)
	}
	w.permissions.mu.Lock()
	w.permissions.inbox = append(w.permissions.inbox, pending[0])
	w.permissions.mu.Unlock()
	w.inboxView.Update(w.boardInbox())
	if !w.inboxView.Begin('a') {
		t.Fatal("Board did not accept decision")
	}
	decision, ok := w.inboxView.Confirm()
	if !ok {
		t.Fatal("Board did not confirm decision")
	}
	if err := w.decideInbox(t.Context(), decision); err != nil {
		t.Fatal(err)
	}
	tr.mu.Lock()
	sent := append([]string(nil), tr.sent...)
	tr.mu.Unlock()
	found := false
	for _, text := range sent {
		found = found || strings.Contains(text, "applied: "+path)
	}
	if !found || len(host.PendingPermissions()) != 0 {
		t.Fatalf("Board did not use host delivery: %+v", sent)
	}
}

func TestHostSettingProposalBoardUsesHostDelivery(t *testing.T) {
	w, root, dir, tr := nativeChatLaunchFixture(t)
	host, err := app.NewExecutionHost(w.runtime)
	if err != nil {
		t.Fatal(err)
	}
	defer host.Shutdown(context.Background())
	w.AttachExecutionHost(host)
	_, _, dir, err = w.prepareProposalMCP(t.Context(), "claude", root, nil, nil, dir)
	if err != nil {
		t.Fatal(err)
	}
	tr.session.SessionID = "native-session"
	w.attachNativeChat(tr, root, dir, nil, nil, nil, "", false, "claude")
	w.activateNativeProposalMCP(dir)
	lease := w.proposalMCP.active
	object := "/marshal settings rework-limit 3"
	raw, _ := json.Marshal(map[string]any{"submission_id": "board-setting", "proposal": map[string]string{"action": "setting", "key": "rework-limit", "value": "3"}})
	if _, err := w.handleProposalMCP(t.Context(), lease, "submit", raw); err != nil {
		t.Fatal(err)
	}
	pending := host.PendingPermissions()
	if len(pending) != 1 {
		t.Fatalf("pending requests: %+v", pending)
	}
	w.permissions.mu.Lock()
	w.permissions.inbox = append(w.permissions.inbox, pending[0])
	w.permissions.mu.Unlock()
	w.inboxView.Update(w.boardInbox())
	if !w.inboxView.Begin('a') {
		t.Fatal("Board did not accept decision")
	}
	item, ok := w.inboxView.Current()
	if !ok {
		t.Fatal("missing Board item")
	}
	w.inboxView.Input(item.Canonical)
	decision, ok := w.inboxView.Confirm()
	if !ok {
		t.Fatal("Board did not confirm decision")
	}
	if err := w.decideInbox(t.Context(), decision); err != nil {
		t.Fatal(err)
	}
	tr.mu.Lock()
	sent := append([]string(nil), tr.sent...)
	tr.mu.Unlock()
	found := false
	for _, text := range sent {
		found = found || strings.Contains(text, "applied: "+object)
	}
	if !found || len(host.PendingPermissions()) != 0 {
		t.Fatalf("Board did not use host delivery: %+v", sent)
	}
}

func TestHostSettingDecisionFromReplacementBoard(t *testing.T) {
	w, root, dir, tr := nativeChatLaunchFixture(t)
	host, err := app.NewExecutionHost(w.runtime)
	if err != nil {
		t.Fatal(err)
	}
	defer host.Shutdown(context.Background())
	w.AttachExecutionHost(host)
	_, _, dir, err = w.prepareProposalMCP(t.Context(), "claude", root, nil, nil, dir)
	if err != nil {
		t.Fatal(err)
	}
	tr.session.SessionID = "native-settings-session"
	w.attachNativeChat(tr, root, dir, nil, nil, nil, "", false, "claude")
	w.activateNativeProposalMCP(dir)
	lease := w.proposalMCP.active
	w.Close()
	if _, err := w.handleProposalMCP(t.Context(), lease, "submit", json.RawMessage(`{"submission_id":"replacement-setting","proposal":{"action":"setting","key":"rework-limit","value":"3"}}`)); err != nil {
		t.Fatal(err)
	}
	replacement := NewWorkspace(w.store, w.projectID, w.sessionID)
	replacement.workDir = root
	replacement.AttachRuntime(w.runtime, w.projectIdentity)
	replacement.AttachExecutionHost(host)
	defer replacement.Close()
	pending := host.PendingPermissions()
	if len(pending) != 1 {
		t.Fatalf("pending permissions: %+v", pending)
	}
	replacement.permissions.mu.Lock()
	replacement.permissions.inbox = append(replacement.permissions.inbox, pending[0])
	replacement.permissions.mu.Unlock()
	replacement.inboxView.Update(replacement.boardInbox())
	if !replacement.inboxView.Begin('a') {
		t.Fatal("Board did not begin decision")
	}
	item, ok := replacement.inboxView.Current()
	if !ok {
		t.Fatal("Board lost request")
	}
	replacement.inboxView.Input(item.Canonical)
	decision, ok := replacement.inboxView.Confirm()
	if !ok {
		t.Fatal("Board did not confirm decision")
	}
	if err := replacement.decideInbox(t.Context(), decision); err != nil {
		t.Fatal(err)
	}
	tr.mu.Lock()
	sent := append([]string(nil), tr.sent...)
	tr.mu.Unlock()
	if len(sent) != 1 || !strings.Contains(sent[0], "applied: /marshal settings rework-limit 3") || len(host.PendingPermissions()) != 0 {
		t.Fatalf("replacement Board did not deliver through host: %+v", sent)
	}
	if _, err := w.handleProposalMCP(t.Context(), lease, "submit", json.RawMessage(`{"submission_id":"revoked-setting","proposal":{"action":"setting","key":"rework-limit","value":"4"}}`)); err != nil {
		t.Fatal(err)
	}
	pending = host.PendingPermissions()
	if len(pending) != 1 {
		t.Fatalf("pending before revocation: %+v", pending)
	}
	w.revokeProposalLease(lease)
	if err := replacement.decidePermission(t.Context(), pending[0], true, "operator inbox; action=a"); err == nil {
		t.Fatal("revoked receiver accepted decision")
	}
	if len(host.PendingPermissions()) != 1 {
		t.Fatal("revoked host decision fell through to local application")
	}
	tr.mu.Lock()
	defer tr.mu.Unlock()
	if len(tr.sent) != 1 {
		t.Fatalf("revoked receiver got another decision: %+v", tr.sent)
	}
}

func TestHostHarnessProposalBoardUsesHostDelivery(t *testing.T) {
	for _, allow := range []bool{false, true} {
		t.Run(fmt.Sprint(allow), func(t *testing.T) {
			w, root, dir, tr := nativeChatLaunchFixture(t)
			host, err := app.NewExecutionHost(w.runtime)
			if err != nil {
				t.Fatal(err)
			}
			defer host.Shutdown(context.Background())
			w.AttachExecutionHost(host)
			_, _, dir, err = w.prepareProposalMCP(t.Context(), "claude", root, nil, nil, dir)
			if err != nil {
				t.Fatal(err)
			}
			tr.session.SessionID = "native-session"
			w.attachNativeChat(tr, root, dir, nil, nil, nil, "", false, "claude")
			w.activateNativeProposalMCP(dir)
			lease := w.proposalMCP.active
			provider := "opencode"
			if allow {
				provider = "unavailable"
			}
			object := "/harness verify " + provider + " opencode/test"
			raw, _ := json.Marshal(map[string]any{"submission_id": "board-harness", "proposal": map[string]string{"action": "harness-verify", "provider": provider, "model": "opencode/test"}})
			if _, err := w.handleProposalMCP(t.Context(), lease, "submit", raw); err != nil {
				t.Fatal(err)
			}
			pending := host.PendingPermissions()
			if len(pending) != 1 {
				t.Fatalf("pending requests: %+v", pending)
			}
			w.permissions.mu.Lock()
			w.permissions.inbox = append(w.permissions.inbox, pending[0])
			w.permissions.mu.Unlock()
			w.inboxView.Update(w.boardInbox())
			action := 'd'
			if allow {
				action = 'a'
			}
			if !w.inboxView.Begin(action) {
				t.Fatal("Board did not accept decision")
			}
			item, ok := w.inboxView.Current()
			if !ok {
				t.Fatal("missing Board item")
			}
			w.inboxView.Input(item.Canonical)
			decision, ok := w.inboxView.Confirm()
			if !ok {
				t.Fatal("Board did not confirm decision")
			}
			if err := w.decideInbox(t.Context(), decision); (err != nil) != allow {
				t.Fatalf("unexpected application result: %v", err)
			}
			tr.mu.Lock()
			sent := append([]string(nil), tr.sent...)
			tr.mu.Unlock()
			outcome := "declined"
			if allow {
				outcome = "failed"
			}
			found := false
			for _, text := range sent {
				found = found || strings.Contains(text, outcome+": "+object)
			}
			if !found || len(host.PendingPermissions()) != 0 {
				t.Fatalf("Board did not use host delivery: %+v", sent)
			}
			w.permissions.mu.Lock()
			remaining := len(w.permissions.inbox)
			w.permissions.mu.Unlock()
			if remaining != 0 {
				t.Fatal("delivered outcome remained in the Board inbox")
			}
		})
	}
}

func TestHostNativeInboxDecisionUsesRetainedReceiver(t *testing.T) {
	w, runtime, tr := boardWithNativeChat(t)
	host, err := app.NewExecutionHost(runtime)
	if err != nil {
		t.Fatal(err)
	}
	defer host.Shutdown(context.Background())
	w.AttachExecutionHost(host)
	brokers := host.Brokers()
	if err := brokers.BindBrokerTransport("launch", "owner", "claude", tr); err != nil {
		t.Fatal(err)
	}
	w.chat.mu.Lock()
	w.chat.hostDecide = func(ctx context.Context, ask chattransport.PermissionAsk, decision chattransport.Decision) error {
		return brokers.DeliverBrokerDecision(ctx, "launch", "owner", "claude", "", ask, decision)
	}
	w.chat.mu.Unlock()
	ask := chattransport.PermissionAsk{ID: "host-call", Provider: "claude", ToolName: "Read", Summary: "reviewed file"}
	w.routeChatAsk(ask)
	w.inboxView.Update(w.boardInbox())
	if !w.inboxView.Begin('a') {
		t.Fatal("Board did not accept decision")
	}
	decision, ok := w.inboxView.Confirm()
	if !ok {
		t.Fatal("Board did not confirm decision")
	}
	if err := w.decideInbox(t.Context(), decision); err != nil {
		t.Fatal(err)
	}
	if got, ok := tr.decision(ask.ID); !ok || !got.Allow {
		t.Fatalf("provider did not receive Board decision: %+v %v", got, ok)
	}
	w.closeNativeChat(true, "")
	ask.ID = "detached-call"
	if err := w.sendNativeDecision(t.Context(), tr, ask, chattransport.Decision{Allow: true}); err != nil {
		t.Fatal(err)
	}
	if got, ok := tr.decision(ask.ID); !ok || !got.Allow {
		t.Fatal("detached receiver lost decision")
	}
	brokers.ReleaseBrokerTransport("launch")
	ask.ID = "revoked-call"
	if err := w.sendNativeDecision(t.Context(), tr, ask, chattransport.Decision{Allow: true}); err == nil {
		t.Fatal("revoked host delivery fell through to Workspace receiver")
	}
	if _, ok := tr.decision(ask.ID); ok {
		t.Fatal("revoked receiver got a decision")
	}
}

func TestHostNativeDecisionSubmitsWithoutLocalFallback(t *testing.T) {
	w, root, dir, tr := nativeChatLaunchFixture(t)
	host, err := app.NewExecutionHost(w.runtime)
	if err != nil {
		t.Fatal(err)
	}
	defer host.Shutdown(context.Background())
	w.AttachExecutionHost(host)
	_, _, dir, err = w.prepareProposalMCP(t.Context(), "claude", root, nil, nil, dir)
	if err != nil {
		t.Fatal(err)
	}
	tr.session.SessionID = "native-session"
	w.attachNativeChat(tr, root, dir, nil, nil, nil, "", false, "claude")
	w.activateNativeProposalMCP(dir)
	refused := errors.New("host unavailable")
	client := &mutationClient{err: refused}
	w.executionClient = client
	ask := chattransport.PermissionAsk{ID: "reviewed-call", Provider: "claude", ToolName: "Read", Input: json.RawMessage(`{"path":"file"}`), Summary: "read file"}
	if err := w.sendNativeDecision(t.Context(), tr, ask, chattransport.Decision{Allow: true, Message: "reviewed"}); !errors.Is(err, refused) {
		t.Fatalf("host refusal: %v", err)
	}
	op, ok := client.command.Operation.(control.ChatDecide)
	if !ok || op.AskID != ask.ID || op.Input != string(ask.Input) || op.ToolName != ask.ToolName || !op.Allow || op.Message != "reviewed" || op.Launch == "" || client.command.TargetID != op.Launch || client.command.ProjectID != w.runtime.ProjectIdentity() {
		t.Fatalf("lost decision binding: %+v", client.command)
	}
	if _, delivered := tr.decision(ask.ID); delivered {
		t.Fatal("host refusal fell back to local transport")
	}
}

func TestHostProposalDecisionFromReplacementBoard(t *testing.T) {
	for _, allow := range []bool{false, true} {
		t.Run(fmt.Sprint(allow), func(t *testing.T) {
			w, root, dir, tr := nativeChatLaunchFixture(t)
			host, err := app.NewExecutionHost(w.runtime)
			if err != nil {
				t.Fatal(err)
			}
			defer host.Shutdown(context.Background())
			w.AttachExecutionHost(host)
			_, _, dir, err = w.prepareProposalMCP(t.Context(), "claude", root, nil, nil, dir)
			if err != nil {
				t.Fatal(err)
			}
			tr.session.SessionID = "retained-session"
			w.attachNativeChat(tr, root, dir, nil, nil, nil, "", false, "claude")
			w.activateNativeProposalMCP(dir)
			lease := w.proposalMCP.active
			w.Close()

			// The retained broker admits a new request after the launching
			// terminal has closed. The new Board has no local launch lease.
			// v0.9.2 ("Limits that only tighten"): control strict would apply
			// at once; a rework-limit raise waits for the owner's Inbox.
			raw := json.RawMessage(`{"submission_id":"replacement-setting","proposal":{"action":"setting","key":"rework-limit","value":"3"}}`)
			if _, err := w.handleProposalMCP(t.Context(), lease, "submit", raw); err != nil {
				t.Fatal(err)
			}
			board, err := StartHostBoard(t.Context(), w.runtime, host)
			if err != nil {
				t.Fatal(err)
			}
			defer board.Close()
			replacement := board.workspace
			if replacement.proposalMCP.active != nil {
				t.Fatal("replacement unexpectedly owns a launch")
			}
			items := replacement.boardInbox()
			if len(items) != 1 {
				t.Fatalf("headless inbox lost host request: %+v", items)
			}
			w.permissions.mu.Lock()
			w.permissions.inbox = append(w.permissions.inbox, items[0].Request)
			w.permissions.mu.Unlock()
			replacement.inboxView.Update(items)
			action := 'd'
			if allow {
				action = 'a'
			}
			if !replacement.inboxView.Begin(action) {
				t.Fatal("Board did not begin decision")
			}
			replacement.inboxView.Input(items[0].Canonical)
			decision, ok := replacement.inboxView.Confirm()
			if !ok {
				t.Fatal("Board did not confirm decision")
			}
			if err := replacement.decideInbox(t.Context(), decision); err != nil {
				t.Fatal(err)
			}
			if len(host.PendingPermissions()) != 0 || len(replacement.boardInbox()) != 0 {
				t.Fatal("settled request remained pending")
			}
			if len(w.boardInbox()) != 0 {
				t.Fatal("another client's cached request survived host settlement")
			}
			settings, err := w.runtime.Store().GetMarshalSettings(t.Context(), w.runtime.ProjectID())
			if err != nil {
				t.Fatal(err)
			}
			if (settings.Value.ReworkLimit == 3) != allow {
				t.Fatalf("decision application: %+v", settings.Value)
			}
			outcome := "declined"
			if allow {
				outcome = "applied"
			}
			tr.mu.Lock()
			defer tr.mu.Unlock()
			if len(tr.sent) != 1 || !strings.Contains(tr.sent[0], outcome+": /marshal settings rework-limit 3") {
				t.Fatalf("retained provider lost outcome: %+v", tr.sent)
			}
		})
	}
}

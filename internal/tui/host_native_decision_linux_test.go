//go:build !governed && linux

package tui

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"testing"

	"github.com/Zen1th53/marshal/internal/app"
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
	_, _, dir, err = w.prepareProposalMCP("claude", root, nil, nil, dir)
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
	_, _, dir, err = w.prepareProposalMCP("claude", root, nil, nil, dir)
	if err != nil {
		t.Fatal(err)
	}
	tr.session.SessionID = "native-session"
	w.attachNativeChat(tr, root, dir, nil, nil, nil, "", false, "claude")
	w.activateNativeProposalMCP(dir)
	lease := w.proposalMCP.active
	object := "/marshal settings control strict"
	raw, _ := json.Marshal(map[string]any{"submission_id": "board-setting", "proposal": map[string]string{"action": "setting", "key": "control", "value": "strict"}})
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
	_, _, dir, err = w.prepareProposalMCP("claude", root, nil, nil, dir)
	if err != nil {
		t.Fatal(err)
	}
	tr.session.SessionID = "native-settings-session"
	w.attachNativeChat(tr, root, dir, nil, nil, nil, "", false, "claude")
	w.activateNativeProposalMCP(dir)
	lease := w.proposalMCP.active
	w.Close()
	if _, err := w.handleProposalMCP(t.Context(), lease, "submit", json.RawMessage(`{"submission_id":"replacement-setting","proposal":{"action":"setting","key":"control","value":"strict"}}`)); err != nil {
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
	if len(sent) != 1 || !strings.Contains(sent[0], "applied: /marshal settings control strict") || len(host.PendingPermissions()) != 0 {
		t.Fatalf("replacement Board did not deliver through host: %+v", sent)
	}
	if _, err := w.handleProposalMCP(t.Context(), lease, "submit", json.RawMessage(`{"submission_id":"revoked-setting","proposal":{"action":"setting","key":"control","value":"free"}}`)); err != nil {
		t.Fatal(err)
	}
	pending = host.PendingPermissions()
	if len(pending) != 1 {
		t.Fatalf("pending before revocation: %+v", pending)
	}
	w.revokeProposalLease(lease)
	if err := replacement.decidePermission(t.Context(), pending[0], true, "operator inbox"); err == nil {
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
			_, _, dir, err = w.prepareProposalMCP("claude", root, nil, nil, dir)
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
	brokers.ReleaseBrokerTransport("launch")
	ask.ID = "revoked-call"
	if err := w.sendNativeDecision(t.Context(), tr, ask, chattransport.Decision{Allow: true}); err == nil {
		t.Fatal("revoked host delivery fell through to Workspace receiver")
	}
	if _, ok := tr.decision(ask.ID); ok {
		t.Fatal("revoked receiver got a decision")
	}
}

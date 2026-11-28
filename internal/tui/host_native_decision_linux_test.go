//go:build !governed && linux

package tui

import (
	"context"
	"testing"

	"github.com/Zen1th53/marshal/internal/app"
	"github.com/Zen1th53/marshal/internal/chattransport"
)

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
	w.closeNativeChat(true)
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

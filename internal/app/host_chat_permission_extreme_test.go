//go:build !governed

package app

import (
	"context"
	"encoding/json"
	"errors"
	"testing"
	"time"

	"github.com/Zen1th53/marshal/internal/chattransport"
)

type permissionBrokerTransport struct {
	testBrokerTransport
	asks     []chattransport.PermissionAsk
	decision chattransport.Decision
	err      error
}

func (t *permissionBrokerTransport) Ask(ctx context.Context, ask chattransport.PermissionAsk) (chattransport.Decision, error) {
	if err := ctx.Err(); err != nil {
		return chattransport.Decision{}, err
	}
	t.asks = append(t.asks, ask)
	return t.decision, t.err
}

func TestHostPermissionPromptUsesAuthenticatedTransportWithoutTerminal(t *testing.T) {
	var brokers HostBrokers
	transport := &permissionBrokerTransport{testBrokerTransport: testBrokerTransport{session: "session"}, decision: chattransport.Decision{Allow: true}}
	launch := MCPLaunch{ID: "launch", Owner: "owner", Provider: "claude", Session: "session"}
	if err := brokers.BindBrokerTransport(launch.ID, launch.Owner, launch.Provider, transport); err != nil {
		t.Fatal(err)
	}
	raw := json.RawMessage(`{"tool_name":"Read","input":{"path":"/reviewed"},"tool_use_id":"call"}`)
	for _, foreign := range []MCPLaunch{
		{ID: "other", Owner: launch.Owner, Provider: launch.Provider, Session: launch.Session},
		{ID: launch.ID, Owner: "other", Provider: launch.Provider, Session: launch.Session},
		{ID: launch.ID, Owner: launch.Owner, Provider: "other", Session: launch.Session},
		{ID: launch.ID, Owner: launch.Owner, Provider: launch.Provider, Session: "other"},
	} {
		if _, err := brokers.AnswerBrokerPermission(t.Context(), foreign, raw, time.Second); err == nil {
			t.Fatalf("foreign binding accepted: %+v", foreign)
		}
	}
	if len(transport.asks) != 0 {
		t.Fatal("foreign prompt reached receiver")
	}
	out, err := brokers.AnswerBrokerPermission(t.Context(), launch, raw, time.Second)
	if err != nil {
		t.Fatal(err)
	}
	var result struct {
		Behavior     string            `json:"behavior"`
		UpdatedInput map[string]string `json:"updatedInput"`
	}
	if err := json.Unmarshal(out, &result); err != nil || result.Behavior != "allow" || result.UpdatedInput["path"] != "/reviewed" {
		t.Fatalf("answer: %s %v", out, err)
	}
	if len(transport.asks) != 1 || transport.asks[0].ID != "call" || transport.asks[0].ToolName != "Read" {
		t.Fatalf("asks: %+v", transport.asks)
	}
	transport.err = context.DeadlineExceeded
	if out, err := brokers.AnswerBrokerPermission(t.Context(), launch, raw, time.Second); err != nil || string(out) != `{"pending":true}` {
		t.Fatalf("poll: %s %v", out, err)
	}
	cancelled, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err := brokers.AnswerBrokerPermission(cancelled, launch, raw, time.Second); !errors.Is(err, context.Canceled) {
		t.Fatalf("cancellation: %v", err)
	}
	brokers.ReleaseBrokerTransport(launch.ID)
	if _, err := brokers.AnswerBrokerPermission(t.Context(), launch, raw, time.Second); err == nil {
		t.Fatal("revoked receiver accepted a prompt")
	}
	if err := brokers.BindBrokerTransport(launch.ID, launch.Owner, launch.Provider, transport); err != nil {
		t.Fatal(err)
	}
	brokers.shutdown()
	if _, err := brokers.AnswerBrokerPermission(t.Context(), launch, raw, time.Second); err == nil {
		t.Fatal("shutdown accepted a prompt")
	}
}

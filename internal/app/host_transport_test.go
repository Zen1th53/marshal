package app

import (
	"context"
	"errors"
	"github.com/Zen1th53/marshal/internal/chattransport"
	"os"
	"testing"
	"time"
)

type testBrokerTransport struct {
	closed  int
	session string
}

func (t *testBrokerTransport) Close() error      { t.closed++; return nil }
func (t *testBrokerTransport) SessionID() string { return t.session }

func TestBrokerTransportIdentityAndShutdown(t *testing.T) {
	var brokers HostBrokers
	transport := &testBrokerTransport{session: "session-one"}
	if err := brokers.BindBrokerTransport("launch-one", "chat-one", "codex", transport); err != nil {
		t.Fatal(err)
	}
	if _, ok := brokers.BrokerTransportSession("launch-one", "other-chat", "codex"); ok {
		t.Fatal("accepted another owner")
	}
	if _, ok := brokers.BrokerTransportSession("launch-one", "chat-one", "other-provider"); ok {
		t.Fatal("accepted another provider")
	}
	if session, ok := brokers.BrokerTransportSession("launch-one", "chat-one", "codex"); !ok || session != "session-one" {
		t.Fatal("lost transport binding")
	}
	brokers.shutdown()
	if transport.closed != 1 {
		t.Fatalf("transport closed %d times", transport.closed)
	}
	brokers.shutdown()
	if transport.closed != 1 {
		t.Fatal("shutdown closed transport twice")
	}
	if _, ok := brokers.BrokerTransportSession("launch-one", "chat-one", "codex"); ok {
		t.Fatal("shutdown retained authority")
	}
	if err := brokers.BindBrokerTransport("launch-two", "chat-two", "codex", transport); err == nil {
		t.Fatal("shutdown admitted transport")
	}
}

type receivingBrokerTransport struct {
	testBrokerTransport
	turns []chattransport.Turn
	err   error
}

func (t *receivingBrokerTransport) Send(_ context.Context, turn chattransport.Turn) error {
	if t.err != nil {
		return t.err
	}
	t.turns = append(t.turns, turn)
	return nil
}

func TestBrokerDeliveryWithoutTerminal(t *testing.T) {
	var brokers HostBrokers
	transport := &receivingBrokerTransport{testBrokerTransport: testBrokerTransport{session: "session"}}
	if err := brokers.BindBrokerTransport("launch", "owner", "provider", transport); err != nil {
		t.Fatal(err)
	}
	turn := chattransport.Turn{ID: "answer", Text: "Use the reviewed option."}
	for _, binding := range [][4]string{
		{"foreign", "owner", "provider", "session"},
		{"launch", "foreign", "provider", "session"},
		{"launch", "owner", "foreign", "session"},
		{"launch", "owner", "provider", "foreign"},
	} {
		if err := brokers.DeliverBrokerTurn(t.Context(), binding[0], binding[1], binding[2], binding[3], turn); err == nil {
			t.Fatalf("accepted foreign delivery: %v", binding)
		}
	}
	cancelled, cancel := context.WithCancel(t.Context())
	cancel()
	if err := brokers.DeliverBrokerTurn(cancelled, "launch", "owner", "provider", "session", turn); !errors.Is(err, context.Canceled) {
		t.Fatalf("cancelled: %v", err)
	}
	transport.err = errors.New("receiver unavailable")
	if err := brokers.DeliverBrokerTurn(t.Context(), "launch", "owner", "provider", "session", turn); !errors.Is(err, transport.err) {
		t.Fatalf("lost delivery failure: %v", err)
	}
	transport.err = nil
	if err := brokers.DeliverBrokerTurn(t.Context(), "launch", "owner", "provider", "session", turn); err != nil {
		t.Fatal(err)
	}
	if len(transport.turns) != 1 || transport.turns[0] != turn {
		t.Fatalf("delivery changed: %+v", transport.turns)
	}
	brokers.ReleaseBrokerTransport("launch")
	if err := brokers.DeliverBrokerTurn(t.Context(), "launch", "owner", "provider", "session", turn); err == nil {
		t.Fatal("delivered to revoked receiver")
	}
	if len(transport.turns) != 1 {
		t.Fatal("revoked delivery reached receiver")
	}
}

type blockedBrokerTransport struct {
	entered chan struct{}
	closed  chan struct{}
}

func (t *blockedBrokerTransport) SessionID() string { return "session" }
func (t *blockedBrokerTransport) Close() error      { close(t.closed); return nil }
func (t *blockedBrokerTransport) Send(ctx context.Context, _ chattransport.Turn) error {
	close(t.entered)
	select {
	case <-t.closed:
		return os.ErrClosed
	case <-ctx.Done():
		return ctx.Err()
	}
}

func TestBrokerShutdownClosesBlockedDelivery(t *testing.T) {
	var brokers HostBrokers
	transport := &blockedBrokerTransport{entered: make(chan struct{}), closed: make(chan struct{})}
	if err := brokers.BindBrokerTransport("launch", "owner", "provider", transport); err != nil {
		t.Fatal(err)
	}
	result := make(chan error, 1)
	go func() {
		result <- brokers.DeliverBrokerTurn(t.Context(), "launch", "owner", "provider", "session", chattransport.Turn{ID: "blocked", Text: "answer"})
	}()
	select {
	case <-transport.entered:
	case <-time.After(5 * time.Second):
		t.Fatal("delivery did not reach receiver")
	}
	stopped := make(chan struct{})
	go func() { brokers.shutdown(); close(stopped) }()
	select {
	case <-stopped:
	case <-time.After(5 * time.Second):
		t.Fatal("shutdown blocked behind transport I/O")
	}
	if err := <-result; !errors.Is(err, os.ErrClosed) {
		t.Fatalf("blocked delivery: %v", err)
	}
	if err := brokers.DeliverBrokerTurn(t.Context(), "launch", "owner", "provider", "session", chattransport.Turn{Text: "late"}); err == nil {
		t.Fatal("shutdown admitted a delivery")
	}
}

type decidingBrokerTransport struct {
	testBrokerTransport
	ask      chattransport.PermissionAsk
	decision chattransport.Decision
	err      error
	calls    int
}

func (t *decidingBrokerTransport) Decide(_ context.Context, ask chattransport.PermissionAsk, decision chattransport.Decision) error {
	t.calls++
	t.ask, t.decision = ask, decision
	return t.err
}

func TestBrokerDecisionDeliveryWithoutTerminal(t *testing.T) {
	var brokers HostBrokers
	transport := &decidingBrokerTransport{testBrokerTransport: testBrokerTransport{session: "session"}}
	if err := brokers.BindBrokerTransport("launch", "owner", "provider", transport); err != nil {
		t.Fatal(err)
	}
	ask := chattransport.PermissionAsk{ID: "call", ToolName: "Read", Input: []byte(`{"path":"/reviewed"}`)}
	decision := chattransport.Decision{Allow: false, Message: "Owner declined this read."}
	for _, binding := range [][4]string{
		{"other", "owner", "provider", "session"},
		{"launch", "other", "provider", "session"},
		{"launch", "owner", "other", "session"},
		{"launch", "owner", "provider", "other"},
	} {
		if err := brokers.DeliverBrokerDecision(t.Context(), binding[0], binding[1], binding[2], binding[3], ask, decision); err == nil {
			t.Fatalf("accepted foreign binding: %v", binding)
		}
	}
	cancelled, cancel := context.WithCancel(t.Context())
	cancel()
	if err := brokers.DeliverBrokerDecision(cancelled, "launch", "owner", "provider", "session", ask, decision); !errors.Is(err, context.Canceled) {
		t.Fatalf("cancelled delivery: %v", err)
	}
	if transport.calls != 0 {
		t.Fatal("invalid delivery reached receiver")
	}
	if err := brokers.DeliverBrokerDecision(t.Context(), "launch", "owner", "provider", "session", ask, decision); err != nil {
		t.Fatal(err)
	}
	if transport.calls != 1 || transport.ask.ID != ask.ID || transport.ask.ToolName != ask.ToolName || string(transport.ask.Input) != string(ask.Input) || transport.decision.Allow != decision.Allow || transport.decision.Message != decision.Message {
		t.Fatal("decision lost its reviewed binding or rationale")
	}
	transport.err = errors.New("delivery failed")
	if err := brokers.DeliverBrokerDecision(t.Context(), "launch", "owner", "provider", "session", ask, decision); !errors.Is(err, transport.err) {
		t.Fatalf("lost receiver error: %v", err)
	}
	brokers.ReleaseBrokerTransport("launch")
	if err := brokers.DeliverBrokerDecision(t.Context(), "launch", "owner", "provider", "session", ask, decision); err == nil {
		t.Fatal("revoked launch received decision")
	}
	if err := brokers.BindBrokerTransport("launch", "owner", "provider", transport); err != nil {
		t.Fatal(err)
	}
	brokers.shutdown()
	if err := brokers.DeliverBrokerDecision(t.Context(), "launch", "owner", "provider", "session", ask, decision); err == nil {
		t.Fatal("shutdown received decision")
	}
	if transport.calls != 2 {
		t.Fatalf("invalid delivery reached receiver: %d", transport.calls)
	}
}

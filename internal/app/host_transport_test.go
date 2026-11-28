package app

import "testing"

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

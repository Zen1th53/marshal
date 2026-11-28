package app

import "testing"

type shutdownOrderTransport struct {
	t       *testing.T
	revoked *bool
}

func (s shutdownOrderTransport) SessionID() string { return "session" }
func (s shutdownOrderTransport) Close() error {
	if !*s.revoked {
		s.t.Error("transport closed before authority was revoked")
	}
	return nil
}

func TestBrokerShutdownRevokesBeforeClosingEndpoints(t *testing.T) {
	var brokers HostBrokers
	revoked := false
	if err := brokers.BindBrokerTransport("launch", "owner", "provider", shutdownOrderTransport{t, &revoked}); err != nil {
		t.Fatal(err)
	}
	lease := &hostBrokerLease{
		revoke: func() {
			revoked = true
			brokers.ReleaseBrokerTransport("launch")
		},
		close: func() {
			if !revoked {
				t.Error("listener closed before authority was revoked")
			}
		},
	}
	brokers.leases = map[*hostBrokerLease]struct{}{lease: {}}
	brokers.shutdown()
	if !revoked {
		t.Fatal("shutdown retained launch authority")
	}
}

package app

import (
	"testing"
	"time"

	"github.com/Zen1th53/marshal/internal/model"
)

func TestPermissionDecisionAuditSurvivesClientReplacement(t *testing.T) {
	r := runtimeForPlan(t)
	for _, event := range []model.Event{
		{ID: "decision", Type: "PERMISSION_DECIDED", ProjectID: r.ProjectID(), Data: map[string]any{"source": "marshal", "approval_binding": "reviewed-binding", "allow": false}},
		{ID: "requested", Type: "PERMISSION_REQUESTED", ProjectID: r.ProjectID(), Data: map[string]any{"source": "marshal"}},
		{ID: "operator", Type: "PERMISSION_DECIDED", ProjectID: r.ProjectID(), Data: map[string]any{"source": "operator"}},
	} {
		event.Timestamp = time.Now().UTC()
		if err := r.RecordPermissionRequest(t.Context(), event); err != nil {
			t.Fatal(err)
		}
	}
	events, err := r.PermissionDecisionEvents(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	if len(events) != 1 || events[0].ID != "decision" || events[0].Data["approval_binding"] != "reviewed-binding" || events[0].Data["allow"] != false {
		t.Fatalf("decision audit lost its provenance: %+v", events)
	}
}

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

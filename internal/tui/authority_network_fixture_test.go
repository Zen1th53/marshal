//go:build linux

package tui

import (
	"net"
	"path/filepath"
	"testing"
	"time"

	"github.com/Zen1th53/marshal/internal/app"
	"github.com/Zen1th53/marshal/internal/events"
	"github.com/Zen1th53/marshal/internal/permission"
)

// liveNetworkRequest publishes a live run that waits for one destination.
func liveNetworkRequest(t *testing.T, rt *app.Runtime) (permission.Request, net.Listener) {
	t.Helper()
	socket := filepath.Join(t.TempDir(), "p.sock")
	listener, err := net.Listen("unix", socket)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = listener.Close() })
	go func() {
		for {
			conn, err := listener.Accept()
			if err != nil {
				return
			}
			_ = conn.Close()
		}
	}()
	req := permission.Request{Kind: "network", RunID: "RUN-owner-card", TaskID: "TASK-owner-card", Object: "packages.example:443", Scope: "this worker run only", Who: "worker-1", Reason: "download a package"}
	for _, e := range []struct {
		id   string
		kind events.EventType
		data map[string]any
	}{
		{"owner-card-scope", events.EventTypeNetworkEgressRequested, map[string]any{"source": "run scope", "allowed_endpoints": []string{}}},
		{"owner-card-refusal", events.EventTypeNetworkEgressNotification, map[string]any{"endpoint": req.Object, "requestable": true}},
	} {
		e.data["scope_socket"], e.data["provider"] = socket, "codex"
		if _, err := rt.Store().Append(t.Context(), events.Event{ID: e.id, Type: e.kind, Subject: "worker-1", RunID: req.RunID, TaskID: req.TaskID, At: time.Now().UTC(), Data: e.data}); err != nil {
			t.Fatal(err)
		}
	}
	return req, listener
}

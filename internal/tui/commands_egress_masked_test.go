//go:build linux

package tui

import (
	"strings"
	"testing"
	"time"

	"github.com/Zen1th53/marshal/internal/events"
)

// What a worker reported stays in the store as it was. /egress reads it from
// there and masks it.
func TestEgressStatusMasksASecretInAStoredAlert(t *testing.T) {
	w, runtime := realControlWorkspace(t, "SESSION-egress-secret")
	token, known := "ghp_"+strings.Repeat("a1B2", 9), "synthetic-known-value"
	w.state.KnownSecrets = []string{known}
	if _, err := runtime.Store().Append(t.Context(), events.Event{
		ID: "stored-refusal", Type: events.EventTypeNetworkEgressNotification, Subject: "worker-1", TaskID: "TASK-old", RunID: "RUN-old", At: time.Now().UTC(),
		Data: map[string]any{"worker": "worker-1", "endpoint": "example.com:443", "message": "worker-1 was refused: login with " + token + " and " + known + " failed"},
	}); err != nil {
		t.Fatal(err)
	}
	alerts, err := runtime.EgressNotifications(t.Context())
	if err != nil || len(alerts) != 1 || !strings.Contains(alerts[0].Message, token) {
		t.Fatalf("the stored alert has no secret to mask: %+v %v", alerts, err)
	}
	for _, line := range []string{"/egress", "/egress status"} {
		out, err := w.cmd.Handle(t.Context(), line)
		if err != nil || !strings.Contains(out, "RUN-old: worker-1 was refused: login with ") || !strings.Contains(out, " failed") {
			t.Fatalf("%s: %q %v", line, out, err)
		}
		if strings.Contains(out, token) || strings.Contains(out, known) {
			t.Errorf("%s shows a secret: %q", line, out)
		}
	}
}

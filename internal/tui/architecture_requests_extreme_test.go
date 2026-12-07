//go:build !governed

package tui

import (
	"encoding/json"
	"os"
	"strings"
	"testing"

	"github.com/Zen1th53/marshal/internal/auth"
)

func TestArchitectureRequestAnswerMCP(t *testing.T) {
	w := &Workspace{}
	lease := &proposalMCPLease{id: "launch-1", provider: "claude", session: "sess-1"}
	ch := w.architectureRequests.open(t.Context(), "req-1").answer
	for _, bad := range []string{
		`{"request_id":"req-1","status":"maybe","reply":"x"}`,
		`{"request_id":"req-1","status":"answered","reply":""}`,
		`{"request_id":"req-1","status":"needs_clarification","reply":"x"}`,
		`{"request_id":"req-1","status":"answered","reply":"x","questions":["why?"]}`,
		`{"request_id":"req-1","status":"answered","reply":"x","provider":"codex"}`,
		`{"request_id":"other","status":"answered","reply":"x"}`,
	} {
		if _, err := w.answerArchitectureRequestMCP(lease, json.RawMessage(bad)); err == nil {
			t.Errorf("accepted %s", bad)
		}
	}
	out, err := w.answerArchitectureRequestMCP(lease, json.RawMessage(`{"request_id":"req-1","status":"needs_clarification","reply":"Which tries?","questions":["Per user or per IP?"]}`))
	if err != nil || !strings.Contains(string(out), "delivered") {
		t.Fatalf("out=%s err=%v", out, err)
	}
	a := <-ch
	if a.Provider != "claude" || a.Session != "sess-1" || a.Questions[0] != "Per user or per IP?" {
		t.Fatalf("answer = %+v: provider and session must come from the lease", a)
	}
}

func TestArchitecturePlanningRestoresStateFolderMode(t *testing.T) {
	w, rt := receiptTestWorkspace(t, "SESSION-architecture-state-mode")
	path := rt.StateDirectory()
	if err := os.Chmod(path, 0o755); err != nil {
		t.Fatal(err)
	}
	ctx, err := w.nativePlanningOwnerContext(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := auth.LocalFromContext(ctx); !ok {
		t.Fatal("planning did not receive local owner authority")
	}
	info, err := os.Lstat(path)
	if err != nil {
		t.Fatal(err)
	}
	if got := info.Mode().Perm(); got != 0o700 {
		t.Errorf("state folder mode = %04o, want 0700", got)
	}
}

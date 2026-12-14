//go:build !governed

package tui

import (
	"encoding/json"
	"errors"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/Zen1th53/marshal/internal/app"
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

// Issue #559: on a page not built from a project contract, the chat's change
// carries the revised selected objects; they belong only to proposed_change.
func TestArchitectureRequestAnswerMCPCarriesRevisedObjects(t *testing.T) {
	w := &Workspace{}
	lease := &proposalMCPLease{id: "launch-1", provider: "claude", session: "sess-1"}
	ch := w.architectureRequests.open(t.Context(), "req-2").answer
	for _, bad := range []string{
		`{"request_id":"req-2","status":"answered","reply":"x","components":[{"id":"a"}]}`,
		`{"request_id":"req-2","status":"needs_clarification","reply":"x","questions":["q?"],"connections":[{"id":"e"}]}`,
		`{"request_id":"req-2","status":"proposed_change","reply":"x","components":["a"]}`,
		`{"request_id":"req-2","status":"proposed_change","reply":"x","components":[null]}`,
	} {
		if _, err := w.answerArchitectureRequestMCP(lease, json.RawMessage(bad)); err == nil {
			t.Errorf("accepted %s", bad)
		}
	}
	out, err := w.answerArchitectureRequestMCP(lease, json.RawMessage(`{"request_id":"req-2","status":"proposed_change","reply":"Renamed.","components":[{"id":"catalog","name":"Rule catalog"}],"connections":[{"id":"e1","source":"a","target":"catalog"}]}`))
	if err != nil || !strings.Contains(string(out), "delivered") {
		t.Fatalf("out=%s err=%v", out, err)
	}
	a := <-ch
	if len(a.Components) != 1 || !strings.Contains(string(a.Components[0]), `"Rule catalog"`) || len(a.Connections) != 1 || a.Session != "sess-1" {
		t.Fatalf("answer = %+v", a)
	}
}

// With no Marshal chat open, a drafted page's request fails at once with what
// to do, instead of waiting ten minutes for an answer nobody can send.
func TestDraftedPageRequestWithNoChatFailsAtOnce(t *testing.T) {
	w, _ := receiptTestWorkspace(t, "SESSION-drafted-no-chat")
	if w.sayPane() != "" || w.nativeChatShown() {
		t.Skip("fixture workspace has a chat")
	}
	started := time.Now()
	_, err := w.forwardArchitectureRequest(t.Context(), app.ArchitectureRequest{ID: "0123456789abcdef01234567", Type: "comment", Text: "Why?"})
	if !errors.Is(err, errArchitectureChatClosed) || time.Since(started) > 5*time.Second {
		t.Fatalf("err = %v after %s", err, time.Since(started))
	}
	if !strings.Contains(err.Error(), "Open the Marshal chat") || !strings.Contains(err.Error(), "Retry request") {
		t.Fatalf("reason is not plain: %v", err)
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

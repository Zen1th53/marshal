//go:build !governed

package tui

import (
	"encoding/json"
	"errors"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/Zen1th53/marshal/internal/authz"
	"github.com/Zen1th53/marshal/internal/statepath"
)

func TestArchitectureRequestAnswerMCP(t *testing.T) {
	w := &Workspace{}
	lease := &proposalMCPLease{id: "launch-1", provider: "claude", session: "sess-1"}
	ch := w.architectureRequests.open("req-1")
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

func TestArchitectureReportsStateFolderMode(t *testing.T) {
	w, rt := receiptTestWorkspace(t, "SESSION-architecture-state-mode")
	path := rt.StateDirectory()
	if err := os.Chmod(path, 0o755); err != nil {
		t.Fatal(err)
	}
	w.openArchitectureReview()

	var answer string
	var isError bool
	for deadline := time.Now().Add(5 * time.Second); ; time.Sleep(5 * time.Millisecond) {
		w.mu.Lock()
		answer, isError = w.answer, w.answerIsError
		w.mu.Unlock()
		if answer != architectureOpening || time.Now().After(deadline) {
			break
		}
	}
	want := "Marshal's state folder " + path + " is mode 0755; it must be 0700. Run: chmod 700 " + path
	log, err := os.ReadFile(statepath.Path(rt.ProjectRoot(), tuiErrorLog...))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(log), "Architecture view failed: "+want+"\n") {
		t.Errorf("TUI log = %q, want the full state-folder error %q", log, want)
	}
	if !isError || answer != "The architecture could not be opened: "+want {
		t.Errorf("architecture answer = %q (error: %t), want the full state-folder error %q", answer, isError, want)
	}
	if _, err := w.nativePlanningOwnerContext(t.Context()); !errors.Is(err, authz.ErrDenied) || err.Error() != want {
		t.Errorf("planning authority error = %v, want authorization denied with %q", err, want)
	}
}

//go:build linux && !governed

package tui

import "testing"

// A chat window that an earlier version left open gets no connection here and
// is no failure either: the Marshal chat can still be started.
func TestAnEarlierChatWindowGetsNoConnectionAndNoFailure(t *testing.T) {
	w, _ := realControlWorkspace(t, "SESSION-earlier-chat-window", false)
	saved := chatBinding{Provider: "codex", SessionID: "exact"}
	if err := w.restoreRecoveredChatMCP(t.Context(), w.providerRoot(), nil, saved); err != nil {
		t.Fatalf("an earlier chat window counts as a failure: %v", err)
	}
	if w.proposalLaunchID() != "" {
		t.Fatal("an earlier chat window received a launch")
	}
	if len(w.proposalMCP.leases) != 0 {
		t.Fatalf("a launch was prepared for a window: %d", len(w.proposalMCP.leases))
	}
}

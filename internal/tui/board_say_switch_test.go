//go:build linux

package tui

import (
	"strings"
	"testing"
)

func TestWaitingMessageStaysWithFirstConversation(t *testing.T) {
	w := emptyBoardWorkspace(t)
	t.Cleanup(w.Close)
	first := withDrawnChat(t, w)
	w.chat.mu.Lock()
	w.chat.turnRunning = true
	w.chat.mu.Unlock()
	const text = "Only for the first conversation."
	w.sayToMarshal(t.Context(), text)
	if echoState(w, text) != sayQueued {
		t.Fatal("message did not wait for the running turn")
	}
	if _, err := w.handleViewChat(t.Context(), []string{"new"}); err != nil {
		t.Fatal(err)
	}
	next := withDrawnChat(t, w)
	chatWaitFor(t, "the waiting message to be refused", func() bool {
		return echoState(w, text) == sayFailed
	})
	if len(first.sentTurns()) != 0 || len(next.sentTurns()) != 0 {
		t.Fatal("a waiting message was delivered across the switch")
	}
	pending, err := w.handleViewChat(t.Context(), []string{"pending"})
	if err != nil || strings.Count(pending, text) != 1 {
		t.Fatalf("recovering the waiting message: %q, %v", pending, err)
	}
}

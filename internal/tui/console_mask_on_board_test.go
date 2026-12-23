//go:build linux

package tui

import (
	"strings"
	"testing"
	"time"

	"github.com/Zen1th53/marshal/internal/redaction"
)

// A key that was sent in a message is hidden on the whole Board: in the
// conversation and in every other place that repeats the message. The provider
// gets what was typed.
func TestSentKeyIsHiddenOnTheWholeBoard(t *testing.T) {
	const key = "sk-ant-api03-Zq7RkW2mNf8TxL4pVb9HsD3cYg6JuE1aQo5iKt0wMzSYNTHETICxxAA"
	const text = "My key is " + key + " keep it."
	w, fake := keysConsole(t)
	w.handleTerminalKey(t.Context(), KeyEvent{Type: KeyPaste, Paste: text, Burst: true, At: time.Now()})
	typeOnBoard(w, newTypingClock(t), "\n", 90*time.Millisecond)
	chatWaitFor(t, "the message at the provider", func() bool { return len(fake.sentTurns()) == 1 })
	if got := fake.sentTurns()[0]; got != text {
		t.Fatalf("the provider got %q", got)
	}
	chatWaitFor(t, "the message on the Board", func() bool { return strings.Contains(waitingFrame(w, 200, 40), "My key is "+redaction.Marker) })
	for _, size := range [][2]int{{200, 40}, {120, 40}, {80, 24}} {
		// A long word is broken over lines, so no part of it may stand there.
		if got := waitingFrame(w, size[0], size[1]); strings.Contains(got, "Zq7RkW2m") || strings.Contains(got, "SYNTHETIC") {
			t.Errorf("at %v the Board shows the key:\n%s", size, got)
		}
	}
}

package tui

import (
	"strings"
	"testing"

	"github.com/Zen1th53/marshal/internal/marshal"
)

// The stop question stays in the footer until it is answered: neither the
// notes of a running build nor the result of other work replaces it, and the
// result shows once the question is gone.
func TestWaitingQuestionStaysInTheFooter(t *testing.T) {
	w := quitTestWorkspace(t)
	defer w.Close()
	shown := func() string {
		w.renderFullView()
		return strings.Join(w.screen.prev, "\n")
	}
	note := func(text string) {
		w.setMarshalPanel(newMarshalPanel("R-1", "claude", marshal.Run{State: marshal.Dispatching}, text))
	}
	note("building order-1 · 0m")
	shown()
	w.handleTerminalKey(t.Context(), KeyEvent{Type: KeyCtrlX})
	for _, text := range []string{"stored Marshal run", "building order-1 · 1m", "stored Marshal run"} {
		note(text)
		if got := shown(); !strings.Contains(got, "Stop running work?") {
			t.Fatalf("the note %q took the stop question off the screen:\n%s", text, got)
		}
	}
	w.setOutput("order-2 is built", false)
	if got := shown(); !strings.Contains(got, "Stop running work?") || strings.Contains(got, "order-2 is built") {
		t.Fatalf("a result took the stop question off the screen:\n%s", got)
	}
	w.handleTerminalKey(t.Context(), runeKey('k'))
	if got := shown(); strings.Contains(got, "Stop running work?") || !strings.Contains(got, "order-2 is built") || w.stopAsk.Load() {
		t.Fatalf("after the answer the waiting result does not show:\n%s", got)
	}
}

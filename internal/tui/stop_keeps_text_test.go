//go:build linux

package tui

import (
	"slices"
	"testing"

	"github.com/Zen1th53/marshal/internal/app/control"
)

// Esc with a half-written message in the Console's line stops the answer that
// runs and leaves the message.
func TestStoppingAnAnswerKeepsTheHalfWrittenMessage(t *testing.T) {
	stop := true
	w, h, _ := offeredComposer(t, control.SessionFacts{Provider: "claude", CLIVersion: "9.8.7",
		Turn: &control.TurnFacts{ID: "t1", State: "running"}, Can: control.Abilities{Stop: &stop}})
	w.homeBoard = true
	w.endOpening()
	w.focusNativeChat(false)
	w.attachConsole("owner")
	w.renderFullView()
	w.composer.SetText("and then ")
	w.handleTerminalKey(t.Context(), KeyEvent{Type: KeyEsc})
	chatWaitFor(t, "the stop", func() bool {
		return slices.Contains(h.operations(), control.SessionOperation(control.StopTurn{Turn: "t1"}))
	})
	if got := w.composer.Text(); got != "and then " {
		t.Fatalf("Esc left %q in the line", got)
	}
}

package tui

import "testing"

func TestConsoleDefaultAtTerminalOpening(t *testing.T) {
	w := consoleStatusWorkspace(t)
	t.Setenv("MARSHAL_REDUCED_MOTION", "1")
	w.startOpening(t.Context())
	defer w.detachConsole()
	w.frameLinesFull(80, 24)
	if c := w.consoleMount; c == nil || c.keys || c.focus == nil || c.thread == nil || c.firstUse == nil {
		t.Fatal("terminal did not open Console ready for input")
	}
	if w.GetUIState().LastCommand != "" {
		t.Fatal("opening Console issued a command")
	}
	consoleViewCommand(t, w, t.Context(), "/view board")
	w.frameLinesFull(80, 24)
	if w.consoleMount != nil || !w.boardVisible() {
		t.Fatal("explicit Board view did not survive repaint")
	}
}

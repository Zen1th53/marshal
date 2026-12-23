//go:build linux

package tui

import (
	"strings"
	"testing"
)

// The owner never focuses the chat by hand: the lists for @ and ? must come from
// the line the Console shows, in both editions.
func TestConsoleEmptyLineOpensTheChatsLists(t *testing.T) {
	w, runtime := realControlWorkspace(t, "SESSION-empty-line", false)
	chooseWorkModeForTest(t, w)
	w.refreshBoardSettings(t.Context())
	w.screen, w.homeBoard = NewScreen(nil), true
	consoleViewCommand(t, w, t.Context(), "/view console")
	w.frameLinesFull(110, 36)
	w.endOpening()

	statusPress(t, w, "?")
	if !w.boardHelp.Load() || w.composing() {
		t.Fatal("? without a conversation did not show the keys")
	}
	w.boardHelp.Store(false)

	consoleThreadAttach(t, w, runtime.ProjectRoot(), newFakeChatTransport())
	w.focusNativeChat(false) // as after /marshal chat typed on the Console's line
	screen := func() string {
		lines, _, _ := w.frameLinesFull(110, 36)
		return StripANSI(strings.Join(lines, "\n"))
	}
	screen()
	statusPress(t, w, "?")
	if got := screen(); !strings.Contains(got, "Shift+Tab") {
		t.Fatalf("? shows no keys:\n%s", got)
	}
	statusPress(t, w, "\x1b")
	w.focusNativeChat(false)
	statusPress(t, w, "@", "g", "a", "r")
	if !w.nativeChatFocused() || w.composer.Text() != "" || w.consoleThreadDraft() != "@gar" {
		t.Fatalf("the text went to %q and %q", w.composer.Text(), w.consoleThreadDraft())
	}
	chatWaitFor(t, "the file list", func() bool { return strings.Contains(screen(), "Project files") })
}

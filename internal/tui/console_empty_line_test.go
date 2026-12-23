//go:build linux

package tui

import (
	"strings"
	"testing"
)

// The owner never focuses the chat by hand: the lists for @ and ? must come from
// the line the Console shows, in both editions.
func TestConsoleEmptyLineOpensTheChatsLists(t *testing.T) {
	w, _ := realControlWorkspace(t, "SESSION-empty-line", false)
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

	consoleThreadAttach(t, w, newFakeChatTransport())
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

// After /view board typed in the conversation the Board has the keys, and what is
// typed into the open list of actions never reaches the Marshal, also when the
// chat beside the Board had the keys.
func TestBoardAndItsListHaveTheKeysAfterTheConsole(t *testing.T) {
	w, _ := realControlWorkspace(t, "SESSION-board-keys", false)
	chooseWorkModeForTest(t, w)
	w.refreshBoardSettings(t.Context())
	w.screen, w.homeBoard = NewScreen(nil), true
	consoleViewCommand(t, w, t.Context(), "/view console")
	w.frameLinesFull(140, 40)
	w.endOpening()
	consoleThreadAttach(t, w, newFakeChatTransport())
	w.frameLinesFull(140, 40)
	statusPress(t, w, "h", "i")
	if !w.nativeChatFocused() || w.consoleThreadDraft() != "hi" {
		t.Fatalf("the Console's line is not the chat's: %q", w.consoleThreadDraft())
	}

	consoleViewCommand(t, w, t.Context(), "/view board")
	w.frameLinesFull(140, 40)
	if w.nativeChatFocused() {
		t.Fatal("the chat still has the keys on the Board")
	}
	for _, chat := range []bool{false, true} {
		w.focusNativeChat(chat)
		statusPress(t, w, "\x0b", "C", "o", "n", "t")
		if !w.palette.IsOpen() || string(w.palette.query) != "Cont" {
			t.Fatalf("chat had the keys %v: list open %v, search %q", chat, w.palette.IsOpen(), string(w.palette.query))
		}
		if got := w.consoleThreadDraft(); got != "hi" {
			t.Fatalf("chat had the keys %v: its text is %q", chat, got)
		}
		statusPress(t, w, "\x0b")
	}
	// Typing /view board on the Board itself moves nothing.
	w.focusNativeChat(true)
	consoleViewCommand(t, w, t.Context(), "/view board")
	if !w.nativeChatFocused() {
		t.Fatal("the chat lost the keys although the Board was already shown")
	}
}

// "Return order-1" chosen while the conversation has the keys: the note goes on
// after the command and nothing of it reaches the Marshal.
func TestReturnFromTheListTakesItsNoteFromTheChat(t *testing.T) {
	w, _ := realControlWorkspace(t, "SESSION-return-note", false)
	chooseWorkModeForTest(t, w)
	w.refreshBoardSettings(t.Context())
	w.screen, w.homeBoard = NewScreen(nil), true
	consoleViewCommand(t, w, t.Context(), "/view console")
	w.frameLinesFull(140, 40)
	w.endOpening()
	consoleThreadAttach(t, w, newFakeChatTransport())
	w.frameLinesFull(140, 40)
	statusPress(t, w, "h", "i", "\x7f", "\x7f")
	if !w.nativeChatFocused() || w.consoleThreadDraft() != "" {
		t.Fatalf("the chat does not have the keys: %q", w.consoleThreadDraft())
	}
	w.runPaletteAction(t.Context(), PaletteAction{ID: "manual.return/order-1", Command: "/marshal return order-1 "})
	statusPress(t, w, "q", "u", "i", "t", " ", "x")
	if got := w.composer.Text(); got != "/marshal return order-1 quit x" {
		t.Fatalf("the command is %q", got)
	}
	if got := w.consoleThreadDraft(); got != "" {
		t.Fatalf("the note went to the chat: %q", got)
	}
}

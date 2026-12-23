//go:build linux

package tui

import "testing"

// ? and @ begin their lists only on an empty line that has the keys: after a
// paste they are text, and with the list of actions open they go to its search.
func TestQuestionMarkAndAtBesideOtherThings(t *testing.T) {
	w, _ := waitingConsole(t, true)
	statusPress(t, w, "\t") // from the keys to the line
	statusPress(t, w, "\x1b[200~see this\x1b[201~")
	statusPress(t, w, "?", "@")
	if got := w.consoleThreadDraft(); got != "see this?@" || w.boardHelp.Load() {
		t.Fatalf("after a paste the line has %q, keys shown %v", got, w.boardHelp.Load())
	}
	statusPress(t, w, "\x0b", "?", "@")
	if !w.palette.IsOpen() || string(w.palette.query) != "?@" || w.consoleThreadDraft() != "see this?@" || w.boardHelp.Load() {
		t.Fatalf("with the list open: search %q, line %q", string(w.palette.query), w.consoleThreadDraft())
	}
}

// A card that waits is not answered by them either, and the message keeps them.
func TestQuestionMarkAndAtBesideAWaitingCard(t *testing.T) {
	w, _ := waitingConsole(t, true)
	statusPress(t, w, "\t")
	dvInbox(w, "one.example")
	waitingFrame(w, 120, 40)
	statusPress(t, w, "@", "a", "?")
	if got := w.consoleThreadDraft(); got != "@a?" {
		t.Errorf("the line has %q", got)
	}
	if len(w.boardInbox()) != 1 || w.typing.ask != nil {
		t.Errorf("the card was answered: %d left, asked %+v", len(w.boardInbox()), w.typing.ask)
	}
}

//go:build linux

package tui

import (
	"strings"
	"testing"
	"time"
)

// keysConsole is the Console with an open conversation and the keyboard on its
// keys, not in its box.
func keysConsole(t *testing.T) (*Workspace, *fakeChatTransport) {
	t.Helper()
	fake := newFakeChatTransport()
	w := mountThreadChat(t, fake)
	w.focusNativeChat(false)
	if c := w.mountedConsole(); c != nil && !c.keys {
		statusPress(t, w, "\t")
	}
	mountedThreadFrame(w)
	if c := w.mountedConsole(); c == nil || !c.keys || w.nativeChatFocused() {
		t.Fatalf("the keyboard is not on the keys:\n%s", mountedThreadFrame(w))
	}
	return w, fake
}

// What is typed in KEYS as a word lands whole in the message box, whichever of
// these letters it begins with. Nothing is sent by it and no key acts.
func TestWordTypedInKeysGoesToTheBox(t *testing.T) {
	w, fake := keysConsole(t)
	c := newTypingClock(t)
	for _, first := range "abcdefghijklmnopqrtuvwxyzABCDEFGHIJKLMNOPQRSTUVWXYZ" {
		text := string(first) + "elp me"
		typeOnBoard(w, c, text, 90*time.Millisecond)
		if got := w.consoleThreadDraft(); got != text {
			t.Errorf("%q: the box holds %q", text, got)
		}
		m := w.mountedConsole()
		if m == nil || m.keys || m.editor.Open || m.panels != nil && m.panels.Open() || w.stopAsk.Load() || w.boardHelp.Load() || w.palette.IsOpen() || w.commandExitRequested() || len(fake.sentTurns()) != 0 {
			t.Fatalf("%q: a key acted or something was sent", text)
		}
		statusPress(t, w, "\x15", "\t") // empties the box; back to the keys
		mountedThreadFrame(w)
		if !m.keys || w.consoleThreadDraft() != "" {
			t.Fatalf("after %q the keyboard is not on the keys", text)
		}
	}
}

// A paste in KEYS goes into the box whole and waits for Enter.
func TestPasteInKeysGoesToTheBox(t *testing.T) {
	w, fake := keysConsole(t)
	const paste = "q\nx\nsecond line"
	w.handleTerminalKey(t.Context(), KeyEvent{Type: KeyPaste, Paste: paste, Burst: true, At: time.Now()})
	if w.consoleThreadDraft() != paste || len(fake.sentTurns()) != 0 || !w.nativeChatFocused() {
		t.Fatalf("the box holds %q, sent %q", w.consoleThreadDraft(), fake.sentTurns())
	}
}

// Letters and Enter that come in one piece open the box and send nothing: the
// owner sees them there first.
func TestBurstWithEnterInKeysIsNotSent(t *testing.T) {
	w, fake := keysConsole(t)
	c := newTypingClock(t)
	typeOnBoard(w, c, "do it\n", 0)
	if got := w.consoleThreadDraft(); got != "do it" || len(fake.sentTurns()) != 0 {
		t.Fatalf("the box holds %q, sent %q", got, fake.sentTurns())
	}
	if got := dvOutput(w); !strings.Contains(got, "Your text is in the message box") {
		t.Fatalf("the owner reads %q", got)
	}
	typeOnBoard(w, c, "\n", 90*time.Millisecond)
	chatWaitFor(t, "the message", func() bool { return len(fake.sentTurns()) == 1 })
	if fake.sentTurns()[0] != "do it" {
		t.Fatalf("sent %q", fake.sentTurns())
	}
}

// y, n, j and k alone start no message: they may be a late answer or a move.
func TestLateAnswerInKeysStartsNoMessage(t *testing.T) {
	for _, key := range []string{"y", "n", "j", "k", "5", " "} {
		w, _ := keysConsole(t)
		typeOnBoard(w, newTypingClock(t), key, 90*time.Millisecond)
		if w.consoleThreadDraft() != "" || w.nativeChatFocused() {
			t.Errorf("%q went into the box: %q", key, w.consoleThreadDraft())
		}
	}
}

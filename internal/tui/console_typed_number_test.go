//go:build linux

package tui

import (
	"strings"
	"testing"
	"time"
)

// askedInTheBox is a conversation with the keyboard in its message box while
// the Marshal's question stands above it.
func askedInTheBox(t *testing.T) (*Workspace, *fakeChatTransport, *typingClock) {
	t.Helper()
	fake := newFakeChatTransport()
	w := mountThreadChat(t, fake)
	askNow(t, w, exampleAskQuestion, exampleAskChoices)
	if c := w.mountedConsole(); c == nil || c.keys || !w.nativeChatFocused() || !c.attention.dock.Numbered("2") {
		t.Fatalf("the question is not above the message box:\n%s", mountedThreadFrame(w))
	}
	return w, fake, newTypingClock(t)
}

func askNow(t *testing.T, w *Workspace, question, choices string) {
	t.Helper()
	p, err := parseMarshalProposal(askProposalLine(question, choices))
	if err != nil {
		t.Fatal(err)
	}
	w.openAsk(p)
	if w.currentAsk() == nil {
		t.Fatal("the question did not open")
	}
	mountedThreadFrame(w)
}

// The number alone and then Enter answers the question on screen, once. A
// number without an answer, and a number inside a longer text, are messages.
func TestNumberTypedInTheBoxAnswersTheQuestion(t *testing.T) {
	for _, c := range []struct {
		name, typed, sent string
		open              bool // the question stays
	}{
		{"its number", "2\n", "leave it", false},
		{"no such answer", "7\n", "7", true},
		{"a longer text", "2 files\n", "2 files", true},
		{"typed again", "1\x7f2\n", "leave it", false},
	} {
		t.Run(c.name, func(t *testing.T) {
			w, fake, clock := askedInTheBox(t)
			for _, r := range c.typed {
				clock.advance(clock.now.Add(90 * time.Millisecond))
				ev := KeyEvent{Type: KeyRune, Rune: r, At: clock.now}
				switch r {
				case '\n':
					ev = KeyEvent{Type: KeyEnter, At: clock.now}
				case '\x7f':
					ev = KeyEvent{Type: KeyBackspace, At: clock.now}
				}
				w.handleTerminalKey(t.Context(), ev)
			}
			chatWaitFor(t, "the message", func() bool { return len(fake.sentTurns()) == 1 })
			if got := fake.sentTurns()[0]; got != c.sent {
				t.Errorf("sent %q, want %q", got, c.sent)
			}
			if got := w.currentAsk() != nil; got != c.open {
				t.Errorf("the question is open: %v, want %v", got, c.open)
			}
			if got := w.consoleThreadDraft(); got != "" {
				t.Errorf("the box still holds %q", got)
			}
		})
	}
}

// Another question came between the number and Enter: nothing is answered and
// nothing is sent, and the owner is told to read it.
func TestNumberForAnotherQuestionAnswersNothing(t *testing.T) {
	w, fake, clock := askedInTheBox(t)
	typeOnBoard(w, clock, "2", 90*time.Millisecond)
	askNow(t, w, "Which colour?", `[{"key":"enter","label":"blue"},{"key":"g","label":"green"}]`)
	typeOnBoard(w, clock, "\n", 90*time.Millisecond)
	if ask := w.currentAsk(); ask == nil || ask.Question != "Which colour?" || len(fake.sentTurns()) != 0 {
		t.Fatalf("the number answered another question: %+v, sent %q", ask, fake.sentTurns())
	}
	if got := dvOutput(w); !strings.Contains(got, "The question on screen has changed. Nothing was sent") {
		t.Fatalf("the owner reads %q", got)
	}
}

// An Enter that came in one piece with the number is not yet an answer; the
// owner's own Enter after it is.
func TestNumberAndEnterInOnePiece(t *testing.T) {
	w, fake, clock := askedInTheBox(t)
	typeOnBoard(w, clock, "2\n", 0)
	if w.currentAsk() == nil || len(fake.sentTurns()) != 0 {
		t.Fatalf("answered at once, sent %q", fake.sentTurns())
	}
	if got := dvOutput(w); !strings.Contains(got, "Press Enter once more") {
		t.Fatalf("the owner reads %q", got)
	}
	typeOnBoard(w, clock, "\n", 90*time.Millisecond)
	chatWaitFor(t, "the answer", func() bool { return len(fake.sentTurns()) == 1 })
	if got := fake.sentTurns()[0]; got != "leave it" || w.currentAsk() != nil {
		t.Fatalf("sent %q, open %v", got, w.currentAsk() != nil)
	}
}

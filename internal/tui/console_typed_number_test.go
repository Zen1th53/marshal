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
	clock := newTypingClock(t)
	clock.advance(clock.now.Add(handCardSettles)) // the owner has read it
	return w, fake, clock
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
	// Typed again, as the notice says, it is the answer.
	typeOnBoard(w, clock, "2", 90*time.Millisecond)
	typeOnBoard(w, clock, "\n", 90*time.Millisecond)
	chatWaitFor(t, "the answer", func() bool { return len(fake.sentTurns()) == 1 })
	if got := fake.sentTurns()[0]; got != "green" || w.currentAsk() != nil {
		t.Fatalf("sent %q, open %v", got, w.currentAsk() != nil)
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

// A number typed as the question appears was typed without reading it: it does
// not answer the question and does not reach the Marshal as a message, which
// would answer it too. Typed again it is the answer.
func TestNumberTypedAsTheQuestionAppears(t *testing.T) {
	for name, before := range map[string]bool{"just after": false, "just before": true} {
		t.Run(name, func(t *testing.T) {
			fake := newFakeChatTransport()
			w := mountThreadChat(t, fake)
			mountedThreadFrame(w)
			key := func(typ KeyType, r rune, at time.Time) {
				w.handleTerminalKey(t.Context(), KeyEvent{Type: typ, Rune: r, At: at})
			}
			if before {
				key(KeyRune, '2', time.Now())
			}
			askNow(t, w, exampleAskQuestion, exampleAskChoices)
			c := w.mountedConsole()
			if c == nil || !c.attention.dock.Numbered("2") {
				t.Fatalf("the question is not on screen:\n%s", mountedThreadFrame(w))
			}
			at := c.attention.drawnAt
			if !before {
				at = at.Add(50 * time.Millisecond)
				key(KeyRune, '2', at)
			}
			key(KeyEnter, 0, at.Add(80*time.Millisecond))
			if w.currentAsk() == nil || len(fake.sentTurns()) != 0 || w.consoleThreadDraft() != "" {
				t.Fatalf("open %v, sent %q, box %q", w.currentAsk() != nil, fake.sentTurns(), w.consoleThreadDraft())
			}
			if got := dvOutput(w); !strings.Contains(got, "Nothing was sent; read it") {
				t.Fatalf("the owner reads %q", got)
			}
			at = at.Add(2 * time.Second)
			key(KeyRune, '2', at)
			key(KeyEnter, 0, at.Add(80*time.Millisecond))
			chatWaitFor(t, "the answer", func() bool { return len(fake.sentTurns()) == 1 })
			if got := fake.sentTurns()[0]; got != "leave it" || w.currentAsk() != nil {
				t.Fatalf("sent %q, open %v", got, w.currentAsk() != nil)
			}
		})
	}
}

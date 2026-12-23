//go:build linux

package tui

import (
	"context"
	"strings"
	"testing"
)

func asActor(t *testing.T, actor string) context.Context {
	return context.WithValue(t.Context(), settingsActorKey{}, actor)
}

// consoleTakesText reports whether the Console is on screen as actor's, with
// draft in its input, and takes the next letter there.
func consoleTakesText(t *testing.T, w *Workspace, actor, draft string) {
	t.Helper()
	lines, _, _ := w.frameLinesFull(120, 40)
	c := w.palette.consoleStatus
	if c == nil || w.consoleMount != c || c.actor != actor || c.keys || c.editor.Open {
		t.Fatalf("the Console is not ready for %q", actor)
	}
	if text := strings.Join(lines, "\n"); !strings.Contains(lines[39], "TYPE") || !strings.Contains(text, draft) {
		t.Fatalf("missing the prompt or the draft %q:\n%s", draft, text)
	}
	if got := w.composer.Text(); got != draft {
		t.Fatalf("the input has %q, want %q", got, draft)
	}
	statusPress(t, w, "z")
	if got := w.composer.Text(); got != draft+"z" {
		t.Fatalf("a letter gave %q after %q", got, draft)
	}
}

func TestDefaultConsoleOfAnotherActorStartsClean(t *testing.T) {
	w := consoleStatusWorkspace(t)
	t.Setenv("MARSHAL_REDUCED_MOTION", "1")
	w.startOpening(t.Context())
	consoleTakesText(t, w, "owner", "")
	owner := w.palette.consoleStatus
	if owner.panels == nil {
		t.Fatal("the owner has no panels")
	}
	// The same person asks again: nothing is lost.
	consoleViewCommand(t, w, t.Context(), "/view console")
	consoleTakesText(t, w, "owner", "z")
	statusPress(t, w, "\t", "S")
	if !owner.keys || !owner.editor.Open {
		t.Fatal("KEYS did not open the status editor")
	}

	consoleViewCommand(t, w, asActor(t, "visitor"), "/view console")
	consoleTakesText(t, w, "visitor", "")
	if visitor := w.palette.consoleStatus; visitor == owner || visitor.panels != nil {
		t.Fatal("a visitor has the owner's panels")
	}
	consoleViewCommand(t, w, t.Context(), "/view console")
	consoleTakesText(t, w, "owner", "")
	if w.palette.consoleStatus.panels == nil {
		t.Fatal("the owner did not get the panels back")
	}
}

func TestOpeningKeepsAConsoleThatIsAttached(t *testing.T) {
	for _, actor := range []string{"owner", "visitor"} {
		t.Run(actor, func(t *testing.T) {
			w := consoleStatusWorkspace(t)
			t.Setenv("MARSHAL_REDUCED_MOTION", "1")
			consoleViewCommand(t, w, asActor(t, actor), "/view console")
			consoleTakesText(t, w, actor, "")
			before := w.palette.consoleStatus
			w.startOpening(t.Context())
			if w.palette.consoleStatus != before {
				t.Fatal("the opening replaced the Console")
			}
			consoleTakesText(t, w, actor, "z")
		})
	}
}

func TestClassicStartHasNoConsole(t *testing.T) {
	w := consoleStatusWorkspace(t)
	t.Setenv("MARSHAL_REDUCED_MOTION", "1")
	w.setBoardView(true)
	w.startOpening(t.Context())
	w.renderFullView()
	if w.palette.consoleStatus != nil || w.consoleMount != nil || w.boardVisible() {
		t.Fatal("the classic view started with the Console")
	}
	statusPress(t, w, "h", "i")
	if got := w.composer.Text(); got != "hi" {
		t.Fatalf("the classic input has %q", got)
	}
	w.composer.SetText("")
	for range 2 {
		consoleViewCommand(t, w, t.Context(), "/view console")
		consoleTakesText(t, w, "owner", "")
		consoleViewCommand(t, w, t.Context(), "/view classic")
		w.renderFullView()
		if w.palette.consoleStatus != nil || w.consoleMount != nil || w.boardVisible() || w.composing() {
			t.Fatal("the classic view kept a part of the Console")
		}
	}
}

// The view changes again and again while the owner writes in the chat. What
// was written stays, F11 enters the chat in both views, and the message is sent
// once.
func TestViewChangesKeepTheChatAndItsKeys(t *testing.T) {
	fake := newFakeChatTransport()
	w := mountThreadChat(t, fake)
	want := ""
	for range 3 {
		for _, view := range []string{"board", "console"} {
			consoleViewCommand(t, w, t.Context(), "/view "+view)
			mountedThreadFrame(w)
			if console := w.consoleMount != nil; console != (view == "console") || !w.boardVisible() {
				t.Fatalf("/view %s: Console on screen: %t", view, console)
			}
			w.focusNativeChat(false)
			w.handleTerminalKey(t.Context(), KeyEvent{Type: KeyF11})
			if !w.nativeChatFocused() {
				t.Fatalf("F11 did not enter the chat in %s", view)
			}
			statusPress(t, w, "x")
			want += "x"
			// On Home the other function keys do nothing, also not in the chat.
			for key := KeyF1; key <= KeyF12; key++ {
				if key != KeyF11 {
					w.handleTerminalKey(t.Context(), KeyEvent{Type: key})
				}
			}
			if got := w.GetUIState().LastCommand; got != "/view "+view || !w.nativeChatFocused() {
				t.Fatalf("a function key in %s ran %q", view, got)
			}
			w.chat.mu.Lock()
			got := w.chat.view.Text()
			w.chat.mu.Unlock()
			if got != want || w.composing() {
				t.Fatalf("the chat's input has %q in %s, want %q; the Board has %q", got, view, want, w.composer.Text())
			}
		}
	}
	w.focusNativeChat(true)
	statusPress(t, w, "\r")
	chatWaitFor(t, "the message", func() bool { return len(fake.sentTurns()) == 1 })
	if got := fake.sentTurns()[0]; got != want {
		t.Errorf("sent %q, want %q", got, want)
	}
}

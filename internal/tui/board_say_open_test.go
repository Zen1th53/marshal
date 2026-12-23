//go:build linux

package tui

import (
	"context"
	"errors"
	"slices"
	"testing"
)

// The first sentence of a new project opens the chat. Messages typed while it
// opens go in their order, each once; when it does not open, all of them are
// back in the line with the reason.
func TestSentenceWithoutChatOpensIt(t *testing.T) {
	for _, fails := range []bool{false, true} {
		w, _, tr := boardWithNativeChat(t)
		w.stopNativeChat()
		probedProvidersReady(w, "claude", "claude")
		w.uiEvents = make(chan func(), 8)
		opened, opens := make(chan struct{}), 0
		openChatToSay = func(w *Workspace, _ context.Context) error {
			opens++
			<-opened
			if fails {
				return errors.New("the provider needs a sign-in.")
			}
			tr = newFakeChatTransport()
			w.attachNativeChat(tr, w.runtime.ProjectRoot(), nil, nil, nil, nil, "", false)
			return nil
		}
		t.Cleanup(func() { openChatToSay = (*Workspace).ensureMarshalChat })
		w.sayFromLine(t.Context(), "Make a file.")
		w.sayFromLine(t.Context(), "Say hello in it.")
		if saved, err := pendingPasteIntents(w.providerRoot()); err != nil || len(saved) != 2 {
			t.Fatalf("saved while the chat opens: %+v, %v", saved, err)
		}
		close(opened)
		for waiting := true; waiting; {
			(<-w.uiEvents)()
			w.say.mu.Lock()
			waiting = len(w.say.opening) > 0
			w.say.mu.Unlock()
		}
		if fails {
			if got := w.composer.Text(); got != "Make a file. Say hello in it." {
				t.Fatalf("composer %q", got)
			}
			if got, want := lastOutput(w), "Not sent: the Marshal chat is not running (the provider needs a sign-in). Your text is back in the line below for a retry."; got != want {
				t.Fatalf("answer %q", got)
			}
			if saved, err := pendingPasteIntents(w.providerRoot()); err != nil || len(saved) != 0 {
				t.Fatalf("saved although it is back in the line: %+v, %v", saved, err)
			}
			continue
		}
		chatWaitFor(t, "the first message", func() bool { return len(tr.sentTurns()) == 1 })
		endChatTurn(w)
		chatWaitFor(t, "both messages", func() bool { return len(tr.sentTurns()) == 2 })
		if got := tr.sentTurns(); !slices.Equal(got, []string{"Make a file.", "Say hello in it."}) || opens != 1 {
			t.Fatalf("sent %q, chat opened %d times", got, opens)
		}
	}
}

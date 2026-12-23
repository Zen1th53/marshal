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
	for _, end := range []string{"open", "refused", "closed again"} {
		fails := end != "open"
		w, _, tr := boardWithNativeChat(t)
		w.stopNativeChat()
		probedProvidersReady(w, "claude", "claude")
		w.uiEvents = make(chan func(), 8)
		opened, opens := make(chan struct{}), 0
		openChatToSay = func(w *Workspace, _ context.Context) error {
			opens++
			<-opened
			switch end {
			case "refused":
				return errors.New("the provider needs a sign-in.")
			case "closed again":
				return nil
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
			if got, why := lastOutput(w), map[string]string{"refused": "the provider needs a sign-in", "closed again": errChatClosed.Error()}[end]; got != "Not sent: the Marshal chat is not running ("+why+"). Your text is back in the line below for a retry." {
				t.Fatalf("%s: answer %q", end, got)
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

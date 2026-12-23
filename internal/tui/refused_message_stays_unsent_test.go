//go:build linux

package tui

import (
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/Zen1th53/marshal/internal/chattransport"
	"github.com/Zen1th53/marshal/internal/tui/board/widgets/chat"
)

// A message that the provider refused stays on the Console as unsent, whatever
// comes after it that is no message: a note or a command.
func TestRefusedMessageStaysUnsentUntilTheNextOne(t *testing.T) {
	w, fake := unsentHostedChat(t, "SESSION-stays-unsent")
	enableManualPlanningForTest(t, w)
	standInProvider(t, func(string) (chattransport.Transport, error) { return fake, nil })
	if w.chatNow() == nil {
		if err := launchHostedFake(t, w); err != nil {
			t.Fatal(err)
		}
	}
	c := w.newConsoleThread()
	t.Cleanup(c.dispose)
	send := func(text string) {
		// The first letter after a command gives the chat the keys back.
		w.focusNativeChat(true)
		consoleThreadType(t, c, text)
		c.key(t.Context(), KeyEvent{Type: KeyEnter})
	}
	const message = "the refused one"
	fake.next <- chattransport.Refuse(errors.New("too long for this provider"))
	send(message)
	chatWaitFor(t, "the refused message as unsent", func() bool { return c.notice().Unsent == message })
	still := func(after string) {
		t.Helper()
		if got := c.notice().Unsent; got != message {
			t.Fatalf("after %s: unsent %q", after, got)
		}
	}
	w.chat.mu.Lock()
	w.chat.view.Append(chat.Entry{Role: chat.Note, At: time.Now(), Text: "order-1 is built."})
	w.chat.mu.Unlock()
	still("a note")
	before := w.outputSeq.Load()
	send("/marshal build T404")
	chatWaitFor(t, "the answer to the command", func() bool { return w.outputSeq.Load() != before })
	still("a command")
	send("the next one")
	chatWaitFor(t, "the next message", func() bool {
		return len(fake.sentTurns()) == 1 && strings.Contains(fake.sentTurns()[0], "the next one") && c.notice().Unsent == ""
	})
}

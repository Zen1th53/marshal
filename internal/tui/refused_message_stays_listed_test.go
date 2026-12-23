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

// A message that the provider refused stays in the Console's list of open
// messages, whatever is said after it: a note, a command, the next message.
func TestRefusedMessageStaysInTheConsolesList(t *testing.T) {
	w, fake := unsentHostedChat(t, "SESSION-stays-unsent")
	enableManualPlanningForTest(t, w)
	standInProvider(t, func(string) (chattransport.Transport, error) { return fake, nil })
	if w.chatNow() == nil {
		if err := launchHostedFake(t, w); err != nil {
			t.Fatal(err)
		}
	}
	w.focusNativeChat(true)
	c := w.newConsoleThread()
	t.Cleanup(c.dispose)
	send := func(text string) {
		w.focusNativeChat(true)
		consoleThreadType(t, c, text)
		c.key(t.Context(), KeyEvent{Type: KeyEnter})
	}
	const message = "the refused one"
	fake.next <- chattransport.Refuse(errors.New("too long for this provider"))
	send(message)
	listed := func() bool {
		_, open := w.consoleThreadCurrent().unsettled()
		return len(open) == 1 && string(open[0].Text) == message && open[0].State == "refused"
	}
	chatWaitFor(t, "the refused message in the list", listed)
	still := func(after string) {
		t.Helper()
		if !listed() {
			t.Fatalf("after %s the list has lost the refused message", after)
		}
	}
	w.chat.mu.Lock()
	w.chat.view.Append(chat.Entry{Role: chat.Note, At: time.Now(), Text: "order-1 is built."})
	w.chat.mu.Unlock()
	still("a note")
	for _, step := range []string{"/marshal build T404", "/marshal review T404"} {
		before := w.outputSeq.Load()
		send(step)
		chatWaitFor(t, "the answer to "+step, func() bool { return w.outputSeq.Load() != before })
		still(step)
	}
	// The next message may stand beside it while it is on its way. The refused
	// one is in every list the host gives meanwhile.
	kept := func() {
		t.Helper()
		log := w.consoleThreadCurrent()
		log.mu.Lock()
		defer log.mu.Unlock()
		if log.queue == nil {
			return // the host has not said
		}
		for _, m := range log.queue.Messages {
			if string(m.Text) == message && m.State == "refused" {
				return
			}
		}
		t.Fatalf("the list has lost the refused message: %+v", log.queue.Messages)
	}
	send("the next one")
	chatWaitFor(t, "the next message", func() bool {
		kept()
		return len(fake.sentTurns()) == 1 && strings.Contains(fake.sentTurns()[0], "the next one")
	})
	chatWaitFor(t, "the refused message alone in the list", func() bool {
		kept()
		return listed()
	})
}

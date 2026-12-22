package tui

import (
	"strings"
	"testing"

	"github.com/Zen1th53/marshal/internal/app"
	"github.com/Zen1th53/marshal/internal/app/control"
	"github.com/Zen1th53/marshal/internal/chattransport"
)

// What the owner writes while the Marshal answers is saved in the host at once.
// After a change only the new words allow something.
func TestWaitingMessageIsInTheHostAndAllowsWhatItSaysLast(t *testing.T) {
	w, _ := realControlWorkspace(t, "SESSION-waiting", false)
	w.screen = NewScreen(nil)
	withChatHost(t, w)
	fake := hostedFake(t, w)
	if err := launchHostedFake(t, w); err != nil {
		t.Fatal(err)
	}
	if receipt := w.sendMarshalChat(t.Context(), w.chatNow(), chattransport.NewTurn("a notice")); receipt.State != app.ChatAccepted {
		t.Fatal(receipt.Err)
	}
	chatWaitFor(t, "the running turn", func() bool { return len(fake.sentTurns()) == 1 && w.marshalAnswering(w.chatNow()) })

	w.sayToMarshal(t.Context(), "merge order-1")
	var waiting []openMessage
	chatWaitFor(t, "the message in the host", func() bool {
		waiting, _ = w.openMessages(t.Context())
		return len(waiting) == 1 && len(w.handedSaid()) == 1
	})
	if left, err := pendingPasteIntents(w.providerRoot()); err != nil || len(left) != 0 {
		t.Fatalf("the message has two keepers: %v, %v", left, err)
	}
	m := waiting[0]
	if listed := strings.Join(w.waitingLines(t.Context()), "\n"); !strings.Contains(listed, string(m.ID)) || !strings.Contains(listed, "merge order-1") {
		t.Fatalf("pending: %q", listed)
	}
	w.chat.mu.Lock()
	bound := w.chat.sent[string(m.ID)]
	bound.dropTarget = "run/order-1"
	bound.mergeTargets = []app.MarshalChatMergeTarget{{RunID: "run", TaskID: "order-1"}}
	w.chat.sent[string(m.ID)] = bound
	w.chat.mu.Unlock()
	if _, err := w.settleConversation(t.Context(), m.conversation, control.EditQueued{Message: m.ID, Revision: m.Revision, Text: "Good morning."}); err != nil {
		t.Fatal(err)
	}

	fake.events <- chattransport.Event{Kind: chattransport.EventResult}
	chatWaitFor(t, "the changed message", func() bool { return len(fake.sentTurns()) == 2 })
	if got := fake.sentTurns()[1]; got != "Good morning." {
		t.Fatalf("sent %q", got)
	}
	w.chat.mu.Lock()
	drop, merge := w.chat.turnDropTarget, w.chat.turnMergeTargets
	w.chat.mu.Unlock()
	if drop != "" || len(merge) != 0 {
		t.Fatalf("the old words still allow %q %v", drop, merge)
	}
}

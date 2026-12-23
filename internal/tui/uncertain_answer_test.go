//go:build linux

package tui

import (
	"errors"
	"strings"
	"testing"
	"time"
)

// Nobody knows whether the next Marshal got the waiting answer: the owner is
// told, and it is not sent a second time, neither there nor to the chat after it.
func TestAWaitingAnswerThatMayHaveArrivedIsNotSentAgain(t *testing.T) {
	w, _ := sayingChat(t, newFakeChatTransport())
	if err := tellMarshal(t.Context(), w, "earlier"); err != nil {
		t.Fatal(err)
	}
	w.openAsk(portableAskProposal(t, "What now?", `[{"key":"enter","label":"go on"},{"key":"s","label":"stop"}]`))
	id := w.currentAsk().ID
	saved := w.chatBinding.beginModeWrite()
	w.answerAsk(0)
	unclear := &failingTransport{newFakeChatTransport(), errors.New("the connection was lost")}
	w.attachNativeChat(unclear, w.providerRoot(), nil, nil, nil, nil, "", false, "codex")
	saved()
	chatWaitFor(t, "the uncertain answer to be told", func() bool {
		return strings.Contains(quitOutput(w), "It is not known whether your answer reached the Marshal")
	})
	next := replaceChat(t, w)
	time.Sleep(3 * sayPoll) // nothing may come, so there is no state to wait for
	if got := unclear.sentTurns(); len(got) != 1 {
		t.Fatalf("sent %d times: %q", len(got), got)
	}
	if got := next.sentTurns(); len(got) != 0 {
		t.Fatalf("sent to the chat after it: %q", got)
	}
	if rec, ok := w.loadAskRecordFromStore(id); !ok || rec.RequestReceipt.IsQueued() {
		t.Fatalf("it still waits to be sent: %+v", rec)
	}
}

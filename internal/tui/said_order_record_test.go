//go:build linux

package tui

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/Zen1th53/marshal/internal/app/control"
	"github.com/Zen1th53/marshal/internal/webboard"
)

func heldNow(w *Workspace) []control.NoteOrder {
	w.heldOrders.mu.Lock()
	defer w.heldOrders.mu.Unlock()
	return append([]control.NoteOrder(nil), w.heldOrders.notes...)
}

// An order said in the chat is recorded once, with its last word: not the first
// "started", and not at all when the words went to the agent.
func TestAnOrderIsRecordedOnceWithItsLastWord(t *testing.T) {
	for _, c := range []struct {
		name   string
		settle func(*saidOrder)
		answer string
		failed bool
	}{
		{"answered at once", func(o *saidOrder) { o.settle("order-1 is merged.", nil, true) }, "order-1 is merged.", false},
		{"refused", func(o *saidOrder) { o.settle("", errors.New("order-1 is not built"), true) }, "order-1 is not built", true},
		{"started, then its command", func(o *saidOrder) {
			o.settle(chatOrderStarted, nil, true)
			answerOrder(context.WithValue(context.Background(), saidOrderKey{}, o), "/marshal merge order-1", "order-1 is merged.", nil)
			o.settle("too late", nil, true)
		}, "order-1 is merged.", false},
		{"for the agent", func(o *saidOrder) {
			o.settle("", nil, false)
			o.settle("too late", nil, true)
		}, "", false},
		{"refused on the page", func(o *saidOrder) {
			o.settleWeb(webboard.Result{Status: "refused", Text: "No."}, "request", true)
		}, "No.", true},
		{"a request of the page", func(o *saidOrder) {
			o.settleWeb(webboard.Result{Text: webCommandSubmitted}, "request-1", true)
			o.answersFor("request-1")
			answerWebOrder("request-1", "order-1 is built.", false)
			answerWebOrder("request-1", "again", true)
		}, "order-1 is built.", false},
		{"answered at once on the page", func(o *saidOrder) {
			o.settleWeb(webboard.Result{Text: "Nothing waits."}, "", true)
		}, "Nothing waits.", false},
	} {
		t.Run(c.name, func(t *testing.T) {
			w, _ := boardWorkspace(t)
			_, o := w.saidOrder(t.Context(), " merge order-1 ")
			c.settle(o)
			if c.answer != "" {
				// No conversation is open, so the record waits for one.
				chatWaitFor(t, "the record", func() bool { return len(heldNow(w)) == 1 })
			}
			w.Close() // ends what still records
			got := heldNow(w)
			if c.answer == "" {
				if len(got) != 0 {
					t.Fatalf("recorded %+v", got)
				}
				return
			}
			if len(got) != 1 || got[0].Text != "merge order-1" || !strings.Contains(got[0].Answer, c.answer) || got[0].Failed != c.failed || got[0].Said.IsZero() {
				t.Fatalf("recorded %+v", got)
			}
		})
	}
}

// Orders that no conversation could take keep to the newest twenty, in order.
func TestOrdersThatWaitForAConversationAreTheNewest(t *testing.T) {
	w, _ := boardWorkspace(t)
	defer w.Close()
	for i := range heldOrdersLimit + 3 {
		w.heldOrders.add(control.NoteOrder{Text: fmt.Sprint(i)})
	}
	w.recordHeldOrders(t.Context(), "nobody") // there is no host: they stay
	got := heldNow(w)
	if len(got) != heldOrdersLimit || got[0].Text != "3" || got[len(got)-1].Text != fmt.Sprint(heldOrdersLimit+2) {
		t.Fatalf("kept %d: %+v", len(got), got)
	}
}

// Once a conversation is open, the orders that waited stand in it.
func TestOrdersThatWaitedStandInTheNextConversation(t *testing.T) {
	w, _ := realControlWorkspace(t, "SESSION-held-orders", false)
	w.screen = NewScreen(nil)
	withChatHost(t, w)
	hostedFake(t, w)
	w.heldOrders.add(control.NoteOrder{Said: time.Now(), Text: "merge order-1", Answer: "order-1 is merged."},
		control.NoteOrder{Said: time.Now(), Text: "merge order-2", Answer: "order-2 is not built", Failed: true})
	if err := launchHostedFake(t, w); err != nil {
		t.Fatal(err)
	}
	w.recordHeldOrders(t.Context(), w.shownConversation())
	if left := heldNow(w); len(left) != 0 {
		t.Fatalf("still waiting: %+v", left)
	}
	reply, err := w.sessionOperation(t.Context(), w.shownConversation(), control.ReadJournal{})
	if err != nil {
		t.Fatal(err)
	}
	var said []string
	for _, r := range reply.Journal.Records {
		if r.Own && r.Text != "" {
			said = append(said, string(r.Text))
		}
	}
	if text := strings.Join(said, "|"); text != "merge order-1|order-1 is merged.|merge order-2|order-2 is not built" {
		t.Fatalf("the conversation has %q", text)
	}
}

package app

import (
	"encoding/json"
	"slices"
	"testing"

	"github.com/Zen1th53/marshal/internal/chattransport"
	"github.com/Zen1th53/marshal/internal/hostlog"
)

func (c *hostChat) answer(rec OwnerQuestion, choice int) OwnerAnswerResult {
	return c.host.AnswerOwnerQuestion(c.host.owner, OwnerAnswerBinding{Project: rec.Project, ID: rec.ID, Launch: rec.Launch, Revision: rec.Revision, Actor: "owner", Choice: choice})
}

// The saved conversations are full, so the answer to a question of the provider is
// refused. The card stays, and takes any answer once there is room.
func TestRefusedAnswerToAProviderCanBeGivenAgain(t *testing.T) {
	hostJournalBytes = 4 << 20
	t.Cleanup(func() { hostJournalBytes = 0 })
	chat := providerAsks(t)
	chat.writesQuestions(drinks("drink", "tea", "coffee"))
	rec := chat.card("Which drink?")
	const filler = "nobody's"
	var last uint64
	for {
		used, limit, err := chat.journal.Room(t.Context())
		if err != nil {
			t.Fatal(err)
		}
		if used > limit-90_000 {
			break
		}
		added, err := chat.journal.Append(t.Context(), filler, hostlog.Entry{Kind: "filler", Payload: make(hostlog.Payload, 20_000)})
		if err != nil {
			t.Fatal(err)
		}
		last = added[0].Seq
	}
	for _, choice := range []int{0, 0, 1} {
		if got := chat.answer(rec, choice); got.Status != "refused" || got.Receipt != nil || got.Record.Status != OwnerQuestionStatusOpen {
			t.Fatalf("a full journal: %+v", got)
		}
		if now := chat.card("Which drink?"); now.ID != rec.ID || now.RequestReceipt != nil {
			t.Fatalf("the card is %+v", now)
		}
	}
	if err := chat.journal.Cut(t.Context(), filler, last, nil); err != nil {
		t.Fatal(err)
	}
	chat.press(rec, 1)
	if got, want := chat.texts(), []string{"text of one", "coffee"}; !slices.Equal(got, want) {
		t.Errorf("the provider got %q, want %q", got, want)
	}
	chat.noCard()
}

// A request that holds its turn: an answer that could not be recorded can be given
// again. Once the request was answered elsewhere, the card goes.
func TestRefusedAnswerToARequestCanBeGivenAgain(t *testing.T) {
	for _, elsewhere := range []bool{false, true} {
		chat := providerAsks(t)
		chat.see(chattransport.Observation{Generation: 1, Turn: "one", Call: "call", Questions: []chattransport.Question{drinks("drink", "tea", "coffee")},
			Ask: &chattransport.PermissionAsk{ID: "ask-q", Provider: "codex", ToolName: "request_user_input", Input: json.RawMessage(`{"q":1}`)}})
		rec := chat.card("Which drink?")
		waits := chat.Asks()[0]
		if elsewhere {
			// The script does not know the request; the answer is recorded all the same.
			_ = chat.Decide(chat.host.owner, HostAnswer{ID: waits.Decision.ID, Message: "no"})
			if len(chat.Asks()) != 0 {
				t.Fatal("the request still waits")
			}
			if got := chat.answer(rec, 1); got.Status != "refused" || got.Record.Status != OwnerQuestionStatusSuperseded {
				t.Errorf("answered elsewhere: %+v", got)
			}
			chat.noCard()
			continue
		}
		other := waits
		other.Decision.Revision += "-other" // the journal refuses an answer to it
		put := func(ask HostAsk) {
			chat.mu.Lock()
			chat.asks[waits.Decision.ID] = ask
			chat.mu.Unlock()
		}
		put(other)
		if got := chat.answer(rec, 1); got.Status != "refused" || got.Receipt != nil {
			t.Fatalf("not recorded: %+v", got)
		}
		put(waits)
		chat.press(chat.card("Which drink?"), 1)
		chat.driver.mu.Lock()
		if len(chat.driver.answers) != 1 || chat.driver.answers[0][0].Values[0] != "coffee" {
			t.Errorf("the provider got %+v", chat.driver.answers)
		}
		chat.driver.mu.Unlock()
	}
}

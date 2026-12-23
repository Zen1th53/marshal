package app

import (
	"context"
	"encoding/json"
	"errors"
	"testing"
	"time"
)

// openQuestion is a host with one open question of a conversation that is live.
func openQuestion(t *testing.T) (h *ExecutionHost, ctx context.Context, asked *ownerAnswerTransport, answer func() OwnerAnswerResult) {
	t.Helper()
	r := architectureServerRuntime(t)
	h, err := NewExecutionHost(r)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = h.Shutdown(context.Background()) })
	local, err := r.OpenLocalControl(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	ctx = local.Context(t.Context())
	source := OwnerQuestionSource{Launch: "old", Owner: "chat", Provider: "codex", Session: "session"}
	asked = &ownerAnswerTransport{session: source.Session}
	if err := h.Brokers().BindBrokerTransport(source.Launch, source.Owner, source.Provider, asked); err != nil {
		t.Fatal(err)
	}
	if err := h.openOwnerQuestion(ctx, source, "question", "Which colour?", []OwnerQuestionChoice{{Key: "enter", Label: "Green"}, {Key: "b", Label: "Blue"}}); err != nil {
		t.Fatal(err)
	}
	return h, ctx, asked, func() OwnerAnswerResult {
		t.Helper()
		rec, err := h.OwnerQuestion(ctx, "question")
		if err != nil {
			t.Fatal(err)
		}
		return h.AnswerOwnerQuestion(ctx, OwnerAnswerBinding{Project: rec.Project, ID: rec.ID, Launch: rec.Launch, Revision: rec.Revision, Actor: "owner:web", Key: "enter"})
	}
}

func questionUntil(t *testing.T, h *ExecutionHost, ctx context.Context, what string, done func(OwnerQuestion) bool) OwnerQuestion {
	t.Helper()
	for deadline := time.Now().Add(20 * time.Second); ; time.Sleep(20 * time.Millisecond) {
		rec, err := h.OwnerQuestion(ctx, "question")
		if err == nil && done(rec) {
			return rec
		}
		if time.Now().After(deadline) {
			t.Fatalf("%s: never; %+v %v", what, rec, err)
		}
	}
}

// Marshal died while the owner's answer was on its way. The next conversation
// does not get the answer by itself: when the old one confirmed it, the question
// is answered; when nobody knows, the owner is asked again.
func TestAnswerOnItsWayWhenTheConversationIsReplaced(t *testing.T) {
	for name, confirmed := range map[string]bool{"confirmed": true, "not confirmed": false} {
		t.Run(name, func(t *testing.T) {
			h, ctx, asked, answer := openQuestion(t)
			asked.err = errors.New("the acknowledgement was lost")
			if got := answer(); got.Err == nil || len(asked.turns) != 1 {
				t.Fatalf("answer: %+v, %d turns", got, len(asked.turns))
			}
			rec, err := h.OwnerQuestion(ctx, "question")
			if err != nil || rec.RequestReceipt == nil || rec.RequestReceipt.DeliveryState != "journaled" {
				t.Fatalf("the answer is not on its way: %+v, %v", rec, err)
			}
			if confirmed {
				receipt := *rec.RequestReceipt
				now := time.Now().UTC()
				receipt.DeliveryState, receipt.AdmittedAt = "admitted", &now
				raw, err := json.Marshal(receipt)
				if err != nil {
					t.Fatal(err)
				}
				if err := h.runtime.store.RecordMarshalProposalMarker(ctx, rec.Project, markerOwnerQuestionAdmissionPrefix+receipt.ReceiptID, string(raw), "admitted"); err != nil {
					t.Fatal(err)
				}
			}
			h.Brokers().ReleaseBrokerTransport("old")
			next := &ownerAnswerTransport{session: "session"}
			if err := h.Brokers().BindBrokerTransport("next", "chat", "codex", next); err != nil {
				t.Fatal(err)
			}
			h.AdoptOwnerQuestion("next", "chat", "codex")
			after := questionUntil(t, h, ctx, "the new receiver", func(q OwnerQuestion) bool { return q.Source.Launch == "next" })
			if after.ID != rec.ID || after.Launch != rec.Launch || after.Revision != rec.Revision {
				t.Errorf("a card on the screen is not valid any more: %+v", after)
			}
			if confirmed {
				if after.Status != OwnerQuestionStatusAnswered || after.AnsweredAt == nil {
					t.Errorf("a confirmed answer: %+v", after)
				}
			} else if after.Status != OwnerQuestionStatusOpen || after.RequestReceipt != nil {
				t.Errorf("the owner is not asked again: %+v", after)
			}
			if len(next.turns) != 0 {
				t.Fatalf("the new conversation got %+v by itself", next.turns)
			}
			if confirmed {
				return
			}
			if got := answer(); got.Err != nil || len(next.turns) != 1 || next.turns[0].Text != "Green" {
				t.Errorf("the second answer: %+v, %+v", got, next.turns)
			}
		})
	}
}

// The conversation cannot be opened for the answer. It was not sent, so the
// question can be answered again, and that answer arrives once.
func TestQuestionCanBeAnsweredAgainWhenNoConversationOpens(t *testing.T) {
	h, ctx, asked, answer := openQuestion(t)
	h.Brokers().ReleaseBrokerTransport("old")
	next := &ownerAnswerTransport{session: "session"}
	tries := make(chan int, 4)
	n := 0
	if err := h.BindChatOpener(func(context.Context, string, bool) (HostConversation, error) {
		n++
		tries <- n
		if n == 1 {
			return HostConversation{}, errors.New("signed out")
		}
		if err := h.Brokers().BindBrokerTransport("next", "chat", "codex", next); err != nil {
			return HostConversation{}, err
		}
		h.AdoptOwnerQuestion("next", "chat", "codex")
		return HostConversation{}, nil
	}); err != nil {
		t.Fatal(err)
	}
	if got := answer(); got.Err != nil || got.Status != OwnerAnswerQueued {
		t.Fatalf("answer: %+v", got)
	}
	<-tries
	if rec := questionUntil(t, h, ctx, "the question open again", func(q OwnerQuestion) bool { return q.RequestReceipt == nil }); rec.Status != OwnerQuestionStatusOpen {
		t.Fatalf("after the failure: %+v", rec)
	}
	if got := answer(); got.Err != nil || got.Status != OwnerAnswerQueued {
		t.Fatalf("second answer: %+v", got)
	}
	questionUntil(t, h, ctx, "the answer", func(q OwnerQuestion) bool { return q.Status == OwnerQuestionStatusAnswered })
	if len(next.turns) != 1 || len(asked.turns) != 0 {
		t.Errorf("the new conversation got %+v, the old one %+v", next.turns, asked.turns)
	}
}

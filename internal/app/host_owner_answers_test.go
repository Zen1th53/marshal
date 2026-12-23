package app

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/Zen1th53/marshal/internal/authz"
	"github.com/Zen1th53/marshal/internal/chattransport"
	"github.com/Zen1th53/marshal/internal/model"
)

type ownerAnswerTransport struct {
	session string
	turns   []chattransport.Turn
	err     error
}

func (t *ownerAnswerTransport) SessionID() string { return t.session }
func (t *ownerAnswerTransport) Close() error      { return nil }
func (t *ownerAnswerTransport) Send(_ context.Context, turn chattransport.Turn) error {
	t.turns = append(t.turns, turn)
	return t.err
}

func TestHostOwnerAnswerWithoutTerminal(t *testing.T) {
	r := architectureServerRuntime(t)
	h, err := NewExecutionHost(r)
	if err != nil {
		t.Fatal(err)
	}
	defer h.Shutdown(context.Background())
	local, err := r.OpenLocalControl(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	ctx := local.Context(t.Context())
	source := OwnerQuestionSource{Launch: "launch", Owner: "chat", Provider: "codex", Session: "session"}
	tr := &ownerAnswerTransport{session: source.Session}
	if err := h.Brokers().BindBrokerTransport(source.Launch, source.Owner, source.Provider, tr); err != nil {
		t.Fatal(err)
	}
	choices := []OwnerQuestionChoice{{Key: "enter", Label: "Reviewed option"}, {Key: "b", Label: "Other option"}}
	if err := h.openOwnerQuestion(t.Context(), source, "question", "Which option?", choices); err != nil {
		t.Fatal(err)
	}
	rec, err := h.CurrentOwnerQuestion(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	req := OwnerAnswerBinding{Project: rec.Project, ID: rec.ID, Launch: rec.Launch, Revision: rec.Revision, Actor: "owner:web", Key: "enter"}
	if result := h.AnswerOwnerQuestion(t.Context(), req); !errors.Is(result.Err, authz.ErrDenied) {
		t.Fatalf("unauthenticated answer: %+v", result)
	}
	for _, change := range []func(*OwnerAnswerBinding){func(r *OwnerAnswerBinding) { r.Project = "other" }, func(r *OwnerAnswerBinding) { r.Launch = "other" }, func(r *OwnerAnswerBinding) { r.Revision++ }, func(r *OwnerAnswerBinding) { r.Actor = "worker" }, func(r *OwnerAnswerBinding) { r.Key = "q" }} {
		changed := req
		change(&changed)
		if got := h.AnswerOwnerQuestion(ctx, changed); got.Err == nil {
			t.Fatalf("changed binding accepted: %+v", changed)
		}
	}
	results := make(chan OwnerAnswerResult, 4)
	start := make(chan struct{})
	for range 4 {
		go func(binding OwnerAnswerBinding) {
			<-start
			results <- h.AnswerOwnerQuestion(ctx, binding)
		}(req)
	}
	close(start)
	answered, replayed := 0, 0
	receiptID := ""
	for range 4 {
		result := <-results
		if result.Err != nil || result.Receipt == nil {
			t.Fatalf("answer: %+v", result)
		}
		switch result.Status {
		case "answered":
			answered++
		case "replayed":
			replayed++
		default:
			t.Fatalf("answer status: %+v", result)
		}
		if receiptID == "" {
			receiptID = result.Receipt.ReceiptID
		}
		if result.Receipt.ReceiptID != receiptID || result.Receipt.Label != choices[0].Label {
			t.Fatalf("changed answer receipt: %+v", result)
		}
	}
	if answered != 1 || replayed != 3 || len(tr.turns) != 1 || tr.turns[0].Text != choices[0].Label || tr.turns[0].ID != receiptID {
		t.Fatalf("concurrent answers: answered=%d replayed=%d turns=%+v", answered, replayed, tr.turns)
	}
	if _, err := h.CurrentOwnerQuestion(t.Context()); !errors.Is(err, model.ErrNotFound) {
		t.Fatalf("answered question stayed open: %v", err)
	}
	if result := h.AnswerOwnerQuestion(ctx, req); result.Err != nil || result.Status != "replayed" || len(tr.turns) != 1 {
		t.Fatalf("replay: %+v", result)
	}
	req.Key = "b"
	if got := h.AnswerOwnerQuestion(ctx, req); got.Err == nil || len(tr.turns) != 1 {
		t.Fatalf("conflicting answer: %+v", got)
	}
}

func TestHostOwnerAnswerSupersessionRevocationAndUncertainDelivery(t *testing.T) {
	r := architectureServerRuntime(t)
	h, err := NewExecutionHost(r)
	if err != nil {
		t.Fatal(err)
	}
	defer h.Shutdown(context.Background())
	local, err := r.OpenLocalControl(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	ctx := local.Context(t.Context())
	source := OwnerQuestionSource{Launch: "launch", Owner: "chat", Provider: "codex", Session: "session"}
	tr := &ownerAnswerTransport{session: source.Session, err: errors.New("acknowledgement lost")}
	if err := h.Brokers().BindBrokerTransport(source.Launch, source.Owner, source.Provider, tr); err != nil {
		t.Fatal(err)
	}
	choices := []OwnerQuestionChoice{{Key: "enter", Label: "One"}, {Key: "b", Label: "Two"}}
	open := func(id string) OwnerAnswerBinding {
		t.Helper()
		if err := h.openOwnerQuestion(ctx, source, id, "Which?", choices); err != nil {
			t.Fatal(err)
		}
		rec, err := h.CurrentOwnerQuestion(ctx)
		if err != nil {
			t.Fatal(err)
		}
		return OwnerAnswerBinding{Project: rec.Project, ID: rec.ID, Launch: rec.Launch, Revision: rec.Revision, Actor: "owner:web", Key: "enter"}
	}
	old := open("old")
	req := open("current")
	if got := h.AnswerOwnerQuestion(ctx, old); got.Err == nil {
		t.Fatal("superseded question answered")
	}
	if got := h.AnswerOwnerQuestion(ctx, req); got.Err == nil {
		t.Fatal("lost acknowledgement accepted")
	}
	tr.err = nil
	if got := h.AnswerOwnerQuestion(ctx, req); got.Err == nil || len(tr.turns) != 1 {
		t.Fatalf("uncertain turn resent: %+v", got)
	}
	// Recovery of a separately persisted acknowledgement finishes the record
	// without calling the receiver again.
	rec, err := h.OwnerQuestion(ctx, req.ID)
	if err != nil {
		t.Fatal(err)
	}
	receipt := *rec.RequestReceipt
	receipt.DeliveryState = "admitted"
	now := rec.OpenedAt
	receipt.AdmittedAt = &now
	raw, err := json.Marshal(receipt)
	if err != nil {
		t.Fatal(err)
	}
	if err := r.store.RecordMarshalProposalMarker(ctx, rec.Project, markerOwnerQuestionAdmissionPrefix+receipt.ReceiptID, string(raw), "admitted"); err != nil {
		t.Fatal(err)
	}
	if got := h.AnswerOwnerQuestion(ctx, req); got.Err != nil || got.Status != "replayed" || len(tr.turns) != 1 {
		t.Fatalf("admission recovery: %+v", got)
	}
	req = open("revoked")
	// A partial opening with a missing pointer repairs the same revision.
	if err := r.store.DeleteMarshalProposalMarker(ctx, req.Project, markerOwnerQuestionCurrentKey); err != nil {
		t.Fatal(err)
	}
	if err := h.openOwnerQuestion(ctx, source, req.ID, "Which?", choices); err != nil {
		t.Fatal(err)
	}
	if current, err := h.CurrentOwnerQuestion(ctx); err != nil || current.Revision != req.Revision {
		t.Fatalf("opening recovery: %+v %v", current, err)
	}
	h.Brokers().ReleaseBrokerTransport(source.Launch)
	if got := h.AnswerOwnerQuestion(ctx, req); got.Err == nil || len(tr.turns) != 1 {
		t.Fatalf("revoked receiver: %+v", got)
	}
	if err := h.SupersedeOwnerQuestion(t.Context(), req); !errors.Is(err, authz.ErrDenied) {
		t.Fatalf("unauthenticated dismissal: %v", err)
	}
	changed := req
	changed.Revision++
	if err := h.SupersedeOwnerQuestion(ctx, changed); !errors.Is(err, model.ErrConflict) {
		t.Fatalf("stale dismissal: %v", err)
	}
	if err := h.SupersedeOwnerQuestion(ctx, req); err != nil {
		t.Fatal(err)
	}
	if _, err := h.CurrentOwnerQuestion(ctx); !errors.Is(err, model.ErrNotFound) {
		t.Fatalf("dismissal left open question: %v", err)
	}
}

type waitingOwnerAnswerTransport struct{ entered chan struct{} }

func (t *waitingOwnerAnswerTransport) SessionID() string { return "session" }
func (t *waitingOwnerAnswerTransport) Close() error      { return nil }
func (t *waitingOwnerAnswerTransport) Send(ctx context.Context, _ chattransport.Turn) error {
	close(t.entered)
	<-ctx.Done()
	return ctx.Err()
}

func TestHostShutdownCancelsOwnerAnswer(t *testing.T) {
	r := architectureServerRuntime(t)
	h, err := NewExecutionHost(r)
	if err != nil {
		t.Fatal(err)
	}
	defer h.Shutdown(context.Background())
	local, err := r.OpenLocalControl(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	source := OwnerQuestionSource{Launch: "launch", Owner: "chat", Provider: "codex", Session: "session"}
	tr := &waitingOwnerAnswerTransport{entered: make(chan struct{})}
	if err := h.Brokers().BindBrokerTransport(source.Launch, source.Owner, source.Provider, tr); err != nil {
		t.Fatal(err)
	}
	if err := h.openOwnerQuestion(t.Context(), source, "question", "Which?", []OwnerQuestionChoice{{Key: "enter", Label: "One"}, {Key: "b", Label: "Two"}}); err != nil {
		t.Fatal(err)
	}
	rec, err := h.CurrentOwnerQuestion(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	done := make(chan OwnerAnswerResult, 1)
	go func() {
		done <- h.AnswerOwnerQuestion(local.Context(t.Context()), OwnerAnswerBinding{Project: rec.Project, ID: rec.ID, Launch: rec.Launch, Revision: rec.Revision, Actor: "owner:web", Key: "enter"})
	}()
	select {
	case <-tr.entered:
	case <-time.After(2 * time.Second):
		t.Fatal("answer did not reach receiver")
	}
	// Provider delivery owns the card until its acknowledgement is known.
	// Other callers must still honor cancellation while waiting for it.
	binding := OwnerAnswerBinding{Project: rec.Project, ID: rec.ID, Launch: rec.Launch, Revision: rec.Revision, Actor: "owner:web", Key: "enter"}
	for _, operation := range []string{"answer", "supersede", "open"} {
		t.Run(operation, func(t *testing.T) {
			waiting, cancel := context.WithCancel(local.Context(t.Context()))
			defer cancel()
			finished := make(chan error, 1)
			go func() {
				switch operation {
				case "answer":
					finished <- h.AnswerOwnerQuestion(waiting, binding).Err
				case "supersede":
					finished <- h.SupersedeOwnerQuestion(waiting, binding)
				case "open":
					finished <- h.openOwnerQuestion(waiting, source, "replacement", "Which?", rec.Choices)
				}
			}()
			cancel()
			select {
			case err := <-finished:
				if !errors.Is(err, context.Canceled) {
					t.Fatalf("waiting operation: %v", err)
				}
			case <-time.After(time.Second):
				t.Fatal("waiting operation ignored cancellation")
			}
		})
	}
	ctx, cancel := context.WithTimeout(t.Context(), 2*time.Second)
	defer cancel()
	if err := h.Shutdown(ctx); err != nil {
		t.Fatal(err)
	}
	if result := <-done; !errors.Is(result.Err, context.Canceled) {
		t.Fatalf("answer not canceled: %+v", result)
	}
}

// A question outlives the conversation that asked it: the host stays for it, and
// an answer opens the conversation again and arrives there once.
func TestHostOwnerQuestionSurvivesTheConversation(t *testing.T) {
	r := architectureServerRuntime(t)
	h, err := NewExecutionHost(r)
	if err != nil {
		t.Fatal(err)
	}
	defer h.Shutdown(context.Background())
	local, err := r.OpenLocalControl(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	ctx := local.Context(t.Context())
	old := OwnerQuestionSource{Launch: "old", Owner: "chat", Provider: "codex", Session: "session"}
	if err := h.openOwnerQuestion(ctx, old, "question", "Which colour?", []OwnerQuestionChoice{{Key: "enter", Label: "Green"}, {Key: "b", Label: "Blue"}}); err != nil {
		t.Fatal(err)
	}
	life := newHostLifetime(h, &HostSessions{}, true)
	if waits, err := life.deciding(ctx); err != nil || !waits {
		t.Fatalf("an open question does not keep the host: %v %v", waits, err)
	}
	next := &ownerAnswerTransport{session: "other session"}
	if err := h.BindChatOpener(func(context.Context, string, bool) (HostConversation, error) {
		if err := h.Brokers().BindBrokerTransport("next", "chat", "codex", next); err != nil {
			return HostConversation{}, err
		}
		h.AdoptOwnerQuestion("next", "chat", "codex")
		return HostConversation{}, nil
	}); err != nil {
		t.Fatal(err)
	}
	rec, err := h.CurrentOwnerQuestion(ctx)
	if err != nil {
		t.Fatal(err)
	}
	req := OwnerAnswerBinding{Project: rec.Project, ID: rec.ID, Launch: rec.Launch, Revision: rec.Revision, Actor: "owner:web", Key: "enter"}
	if got := h.AnswerOwnerQuestion(ctx, req); got.Err != nil || got.Status != OwnerAnswerQueued {
		t.Fatalf("answer: %+v", got)
	}
	for deadline := time.Now().Add(20 * time.Second); ; time.Sleep(50 * time.Millisecond) {
		if rec, err = h.OwnerQuestion(ctx, "question"); err == nil && rec.Status == OwnerQuestionStatusAnswered {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("answer not delivered: %+v %v", rec, err)
		}
	}
	if len(next.turns) != 1 || !strings.Contains(next.turns[0].Text, "Which colour?") || !strings.Contains(next.turns[0].Text, "Green") {
		t.Fatalf("delivered: %+v", next.turns)
	}
	if got := h.AnswerOwnerQuestion(ctx, req); got.Err != nil || got.Status != "replayed" {
		t.Fatalf("replay: %+v", got)
	}
}

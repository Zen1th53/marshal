//go:build !governed && unix

package app

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"github.com/Zen1th53/marshal/internal/proposalmcp"
)

func TestHostOwnerQuestionBrokerWithoutWorkspace(t *testing.T) {
	r := architectureServerRuntime(t)
	if err := r.store.InitMCPProposals(t.Context()); err != nil {
		t.Fatal(err)
	}
	h, err := NewExecutionHost(r)
	if err != nil {
		t.Fatal(err)
	}
	defer h.Shutdown(context.Background())
	local, err := r.OpenLocalControl(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	launch := MCPLaunch{ID: "launch", Owner: "chat", Provider: "codex", Session: "session"}
	tr := &ownerAnswerTransport{session: launch.Session}
	if err := h.Brokers().BindBrokerTransport(launch.ID, launch.Owner, launch.Provider, tr); err != nil {
		t.Fatal(err)
	}
	cfg, closeListener, err := h.Brokers().Listen(func(ctx context.Context, method string, raw json.RawMessage) (json.RawMessage, error) {
		if method == "submit" {
			return h.SubmitProposal(ctx, launch, raw, func(MCPProposalInput) (func(string) error, error) {
				t.Error("owner question reached Workspace fallback")
				return nil, nil
			})
		}
		return r.MCPService(nil).ReadProposalReceipt(ctx, launch, raw)
	}, proposalmcp.Options{}, func() { h.Brokers().ReleaseBrokerTransport(launch.ID) })
	if err != nil {
		t.Fatal(err)
	}
	defer closeListener()
	raw := json.RawMessage(`{"submission_id":"question","proposal":{"action":"ask","question":"Which option?","choices":"[{\"key\":\"enter\",\"label\":\"Reviewed option\"},{\"key\":\"b\",\"label\":\"Other option\"}]"}}`)
	var receipt MCPProposalReceipt
	// An interrupted question opening can resume its local journal writes.
	var args struct {
		Proposal json.RawMessage `json:"proposal"`
	}
	if err := json.Unmarshal(raw, &args); err != nil {
		t.Fatal(err)
	}
	admitted, _, err := r.MCPService(nil).AdmitProposal(t.Context(), launch, "question", args.Proposal)
	if err != nil {
		t.Fatal(err)
	}
	if err := r.MCPService(nil).RecordProposalState(t.Context(), admitted.ID, "applying", "question application admitted"); err != nil {
		t.Fatal(err)
	}
	for range 2 {
		out, err := proposalmcp.Call(t.Context(), cfg, "submit", raw)
		if err != nil {
			t.Fatal(err)
		}
		if err := json.Unmarshal(out, &receipt); err != nil || receipt.State != "applied" {
			t.Fatalf("question receipt: %s %v", out, err)
		}
	}
	pending, err := r.store.PendingMarshalProposals(t.Context(), r.ProjectID())
	if err != nil || len(pending) != 0 {
		t.Fatalf("opened question stayed in pending journal: %+v %v", pending, err)
	}
	rec, err := h.CurrentOwnerQuestion(t.Context())
	if err != nil || rec.ID != receipt.OccurrenceID || rec.Revision != 1 {
		t.Fatalf("question: %+v %v", rec, err)
	}
	req := OwnerAnswerBinding{Project: rec.Project, ID: rec.ID, Launch: rec.Launch, Revision: rec.Revision, Actor: "owner:web", Key: "enter"}
	if result := h.AnswerOwnerQuestion(local.Context(t.Context()), req); result.Err != nil {
		t.Fatalf("answer: %+v", result)
	}
	if len(tr.turns) != 1 || tr.turns[0].Text != "Reviewed option" {
		t.Fatalf("delivery: %+v", tr.turns)
	}
	if _, err := proposalmcp.Call(t.Context(), cfg, "submit", raw); err != nil {
		t.Fatal(err)
	}
	if _, err := h.CurrentOwnerQuestion(t.Context()); err == nil {
		t.Fatal("replay reopened answered question")
	}
}

func TestHostOwnerQuestionValidationBeforeAdmission(t *testing.T) {
	r := architectureServerRuntime(t)
	if err := r.store.InitMCPProposals(t.Context()); err != nil {
		t.Fatal(err)
	}
	h, err := NewExecutionHost(r)
	if err != nil {
		t.Fatal(err)
	}
	defer h.Shutdown(context.Background())
	launch := MCPLaunch{ID: "launch", Owner: "chat", Provider: "codex", Session: "session"}
	validChoices := `[{"key":"enter","label":"One"},{"key":"b","label":"Two"}]`
	invalid := []map[string]string{
		{"action": "ask", "question": "", "choices": validChoices},
		{"action": "ask", "question": "Which?\n", "choices": validChoices},
		{"action": "ask", "question": "Which?", "choices": `[{"key":"a","label":"One"},{"key":"b","label":"Two"}]`},
	}
	oversized := map[string]string{"action": "ask", "question": "Which?", "choices": validChoices}
	payload, _ := json.Marshal(oversized)
	oversized["choices"] += strings.Repeat(" ", proposalmcp.MaxProposalBytes-len(payload)-8)
	invalid = append(invalid, oversized)
	for _, p := range invalid {
		raw, err := json.Marshal(map[string]any{"submission_id": "invalid", "proposal": p})
		if err != nil {
			t.Fatal(err)
		}
		if out, err := h.SubmitProposal(t.Context(), launch, raw, nil); err == nil {
			t.Fatalf("invalid question admitted: %s", out)
		}
	}
	pending, err := r.store.PendingMarshalProposals(t.Context(), r.ProjectID())
	if err != nil || len(pending) != 0 {
		t.Fatalf("invalid questions journaled: %+v %v", pending, err)
	}
	if _, err := h.CurrentOwnerQuestion(t.Context()); err == nil {
		t.Fatal("invalid question opened")
	}
}

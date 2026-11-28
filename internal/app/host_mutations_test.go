package app

import (
	"context"
	"errors"
	"testing"

	"github.com/Zen1th53/marshal/internal/app/control"
	"github.com/Zen1th53/marshal/internal/authz"
	"github.com/Zen1th53/marshal/internal/model"
)

func TestExecutionHostApprovalAuthorityAndReplay(t *testing.T) {
	r := runtimeForPlan(t)
	h, err := NewExecutionHost(r)
	if err != nil {
		t.Fatal(err)
	}
	defer h.Shutdown(context.Background())
	local, err := r.OpenLocalControl(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	owner := local.Context(t.Context())
	e := CommandEnvelope{ProjectID: r.ProjectIdentity(), SessionID: "session", TargetID: "goal-host", IdempotencyKey: "create-host"}
	goal, err := r.CommandCreateGoal(owner, e, "Fix the parser typo.")
	if err != nil {
		t.Fatal(err)
	}
	record, err := r.ResolveDecision(t.Context(), e.SessionID, "goal:"+goal.ID+"@1")
	if err != nil {
		t.Fatal(err)
	}
	c := control.Command{RequestID: "decide-host", IdempotencyKey: "decide-host", ProjectID: e.ProjectID, SessionID: e.SessionID, TargetID: record.ID, ExpectedRevision: record.Version, Operation: control.ApprovalDecide{Digest: record.Digest, Approve: true, Reason: "reviewed"}}
	if _, err := h.Submit(t.Context(), c); !errors.Is(err, authz.ErrDenied) {
		t.Fatalf("anonymous decision: %v", err)
	}
	receipt, err := h.Submit(owner, c)
	if err != nil || receipt.Decision.Status != string(model.ConfirmationApproved) {
		t.Fatalf("decision: %+v %v", receipt, err)
	}
	if replay, err := h.Submit(owner, c); err != nil || replay != receipt {
		t.Fatalf("replay: %+v %v", replay, err)
	}
	if _, err := h.Submit(t.Context(), c); !errors.Is(err, authz.ErrDenied) {
		t.Fatalf("anonymous replay: %v", err)
	}
	c.Operation = control.ApprovalDecide{Digest: record.Digest, Approve: false, Reason: "changed"}
	if _, err := h.Submit(owner, c); !errors.Is(err, model.ErrConflict) {
		t.Fatalf("changed decision: %v", err)
	}
}

func TestExecutionHostChatSendUsesRetainedLaunch(t *testing.T) {
	r := runtimeForPlan(t)
	h, err := NewExecutionHost(r)
	if err != nil {
		t.Fatal(err)
	}
	defer h.Shutdown(context.Background())
	local, err := r.OpenLocalControl(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	tr := &receivingBrokerTransport{testBrokerTransport: testBrokerTransport{session: "session"}}
	if err := h.Brokers().BindBrokerTransport("launch", "owner", "provider", tr); err != nil {
		t.Fatal(err)
	}
	op := control.ChatSend{Launch: "launch", Owner: "owner", Provider: "provider", Session: "session", TurnID: "turn", Text: "reviewed words"}
	c := control.Command{RequestID: "turn", IdempotencyKey: "turn", ProjectID: r.ProjectIdentity(), TargetID: "launch", Operation: op}
	if _, err := h.Submit(t.Context(), c); !errors.Is(err, authz.ErrDenied) {
		t.Fatalf("anonymous send: %v", err)
	}
	owner := local.Context(t.Context())
	for range 2 {
		if receipt, err := h.Submit(owner, c); err != nil || receipt.State != control.Completed {
			t.Fatalf("send: %+v %v", receipt, err)
		}
	}
	if len(tr.turns) != 1 || tr.turns[0].Text != op.Text {
		t.Fatalf("delivery: %+v", tr.turns)
	}
	op.Text = "changed"
	c.Operation = op
	if _, err := h.Submit(owner, c); !errors.Is(err, model.ErrConflict) {
		t.Fatalf("changed replay: %v", err)
	}
	h.Brokers().ReleaseBrokerTransport("launch")
	c.RequestID, c.IdempotencyKey = "revoked", "revoked"
	if receipt, err := h.Submit(owner, c); err == nil || receipt.State != control.Failed {
		t.Fatalf("revoked launch: %+v %v", receipt, err)
	}
	if len(tr.turns) != 1 {
		t.Fatal("revoked send reached receiver")
	}
}

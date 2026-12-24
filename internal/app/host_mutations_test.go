package app

import (
	"context"
	"errors"
	"testing"

	"github.com/Zen1th53/marshal/internal/app/control"
	"github.com/Zen1th53/marshal/internal/authz"
	"github.com/Zen1th53/marshal/internal/chattransport"
	"github.com/Zen1th53/marshal/internal/marshal"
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

// The receiver belongs to the host; the terminal is absent for every decision.
type hostDecisionReceiver struct {
	testBrokerTransport
	asks    []chattransport.PermissionAsk
	answers []chattransport.Decision
}

func (tr *hostDecisionReceiver) Decide(_ context.Context, ask chattransport.PermissionAsk, decision chattransport.Decision) error {
	tr.asks = append(tr.asks, ask)
	tr.answers = append(tr.answers, decision)
	return nil
}

func TestExecutionHostChatDecisionAuthorityReplayAndRevocation(t *testing.T) {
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
	tr := &hostDecisionReceiver{testBrokerTransport: testBrokerTransport{session: "session"}}
	if err := h.Brokers().BindBrokerTransport("launch", "owner", "provider", tr); err != nil {
		t.Fatal(err)
	}
	op := control.ChatDecide{Launch: "launch", Owner: "owner", Provider: "provider", Session: "session", AskID: "call", AskProvider: "provider", ToolName: "Read", Input: `{"path":"file"}`, Summary: "read file", Allow: true, Message: "reviewed"}
	c := control.Command{RequestID: "answer", IdempotencyKey: "answer", ProjectID: r.ProjectIdentity(), TargetID: "launch", Operation: op}
	if _, err := h.Submit(t.Context(), c); !errors.Is(err, authz.ErrDenied) {
		t.Fatalf("anonymous answer: %v", err)
	}
	for range 2 {
		if receipt, err := h.Submit(owner, c); err != nil || receipt.State != control.Completed {
			t.Fatalf("answer: %+v %v", receipt, err)
		}
	}
	if len(tr.asks) != 1 || tr.asks[0].ID != op.AskID || string(tr.asks[0].Input) != op.Input || !tr.answers[0].Allow || tr.answers[0].Message != "reviewed" {
		t.Fatalf("answer binding lost: %+v %+v", tr.asks, tr.answers)
	}
	op.Allow = false
	c.Operation = op
	if _, err := h.Submit(owner, c); !errors.Is(err, model.ErrConflict) {
		t.Fatalf("changed replay: %v", err)
	}
	c.RequestID, c.IdempotencyKey = "foreign", "foreign"
	op.Session = "other-session"
	c.Operation = op
	if receipt, err := h.Submit(owner, c); err == nil || receipt.State != control.Failed {
		t.Fatalf("foreign session: %+v %v", receipt, err)
	}
	h.Brokers().ReleaseBrokerTransport("launch")
	c.RequestID, c.IdempotencyKey = "revoked", "revoked"
	op.Session = "session"
	c.Operation = op
	if receipt, err := h.Submit(owner, c); err == nil || receipt.State != control.Failed {
		t.Fatalf("revoked answer: %+v %v", receipt, err)
	}
	if len(tr.asks) != 1 {
		t.Fatal("refused answer reached provider")
	}
}

// The owner sends the hand-in of a Manual order back from a window that is
// joined to a host in which the order never ran.
func TestExecutionHostReturnsAManualHandIn(t *testing.T) {
	ctx, r, s := manualOrderRuntime(t)
	settings := marshal.DefaultSettings()
	settings.WorkMode = marshal.WorkModeManual
	if _, _, err := r.Store().CommitMarshalSettings(ctx, r.ProjectID(), settings, 0, "owner"); err != nil {
		t.Fatal(err)
	}
	order, err := r.ManualOrder(ctx, s, CommandEnvelope{ProjectID: r.ProjectIdentity(), SessionID: "session", TargetID: "GOAL-host", IdempotencyKey: "host"}, "", "host", manualOrderFor("order-1"))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := r.ManualRunStage(ctx, s, order.RunID, order.Revision, "build", order.TaskID); err != nil {
		t.Fatal(err)
	}
	h, err := NewExecutionHost(r)
	if err != nil {
		t.Fatal(err)
	}
	defer h.Shutdown(context.Background())
	c := control.Command{RequestID: "return-host", IdempotencyKey: "return-host", ProjectID: r.ProjectIdentity(), SessionID: order.RunID, TargetID: order.TaskID, Operation: control.MarshalRunAction{Action: "return", TaskID: order.TaskID, Reason: "lowercase the rest"}}
	if _, err := h.Submit(context.Background(), c); !errors.Is(err, authz.ErrDenied) {
		t.Fatalf("anonymous return: %v", err)
	}
	local, err := r.OpenLocalControl(ctx)
	if err != nil {
		t.Fatal(err)
	}
	receipt, err := h.Submit(local.Context(ctx), c)
	if err != nil || receipt.State != control.Completed {
		t.Fatalf("return: %+v %v", receipt, err)
	}
	if run, err := s.Snapshot(ctx, order.RunID); err != nil || run.Tasks[0].State != marshal.Returned {
		t.Fatalf("returned run = %+v, %v", run, err)
	}
}

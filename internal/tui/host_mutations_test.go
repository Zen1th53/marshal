package tui

import (
	"context"
	"errors"
	"testing"

	"github.com/Zen1th53/marshal/internal/app"
	"github.com/Zen1th53/marshal/internal/app/control"
	"github.com/Zen1th53/marshal/internal/marshal"
)

type mutationClient struct {
	control.Client
	command control.Command
	receipt control.Receipt
	err     error
}

func (c *mutationClient) Submit(_ context.Context, command control.Command) (control.Receipt, error) {
	c.command = command
	return c.receipt, c.err
}

func TestHostMutationsDoNotFallBackToLocalServices(t *testing.T) {
	e := app.CommandEnvelope{ProjectID: "project", SessionID: "run", TargetID: "task", ExpectedVersion: 7, IdempotencyKey: "request"}
	refused := errors.New("host unavailable")
	client := &mutationClient{err: refused}
	w := &Workspace{executionClient: client}
	input := app.RunCommandInput{Operation: "retry", TaskID: "task", TaskDigest: "attempt", FreshSession: true}
	// Nil local services make a fallback observable as a panic.
	if _, err := w.submitMarshalRunAction(nil, t.Context(), e, input); !errors.Is(err, refused) {
		t.Fatal(err)
	}
	want := control.Command{RequestID: "request", IdempotencyKey: "request", ProjectID: "project", SessionID: "run", TargetID: "task", ExpectedRevision: 7, Operation: control.MarshalRunAction{Action: "retry", TaskID: "task", TaskDigest: "attempt", FreshSession: true}}
	if client.command != want {
		t.Fatalf("lost request binding: %+v", client.command)
	}
	a := &runtimeControlAuthority{mutationClient: client}
	decision := app.ApprovalDecision{Envelope: e, Digest: "approval", Approve: true, Reason: "reviewed"}
	if _, err := a.submitApprovalDecision(t.Context(), decision); !errors.Is(err, refused) {
		t.Fatal(err)
	}
	want.Operation = control.ApprovalDecide{Digest: "approval", Approve: true, Reason: "reviewed"}
	if client.command != want {
		t.Fatalf("lost decision binding: %+v", client.command)
	}
	client.err = nil
	client.receipt = control.Receipt{RunCommand: marshal.RunCommand{ID: "request", State: "queued"}}
	got, err := w.submitMarshalRunAction(nil, t.Context(), e, input)
	if err != nil || got != client.receipt.RunCommand {
		t.Fatalf("lost writer receipt: %+v %v", got, err)
	}
}

func TestHostRetryAppliesThroughDurableWriter(t *testing.T) {
	w, runtime := receiptTestWorkspace(t, "host-retry")
	service, _ := seedMarshalRunForReceiptTest(t, w, "retry-run", marshal.Run{State: marshal.Dispatching, Tasks: []marshal.Task{{PlanTaskID: "retry", Worker: "codex", State: marshal.Returned}}})
	host, err := app.NewExecutionHost(runtime)
	if err != nil {
		t.Fatal(err)
	}
	defer host.Shutdown(context.Background())
	w.executionHost, w.executionClient = host, host
	if _, err := w.cmd.handleMarshal(t.Context(), []string{"retry", "retry", "fresh"}); err != nil {
		t.Fatal(err)
	}
	run, err := service.Snapshot(t.Context(), "retry-run")
	if err != nil || len(run.Commands) != 1 || run.Commands[0].State != "applied" || run.Tasks[0].FreshSessionRetries != 1 {
		t.Fatalf("writer result: %+v %v", run, err)
	}
	if receipt, err := host.Receipt(t.Context(), run.Commands[0].ID); err != nil || receipt.RunCommand != run.Commands[0] {
		t.Fatalf("host receipt: %+v %v", receipt, err)
	}
}

func TestHostStopRefusalDoesNotCancelLocalOperation(t *testing.T) {
	w, _ := receiptTestWorkspace(t, "host-stop-refusal")
	client := &mutationClient{err: errors.New("host unavailable")}
	w.executionClient = client
	m := w.marshalSession()
	cancelled := false
	m.runID = "host-run"
	m.cancel = func() { cancelled = true }
	message := w.marshalStop()
	if cancelled || client.command.TargetID != "host-run" || message != "Marshal stop was NOT performed: host unavailable" {
		t.Fatalf("host refusal reached local cancellation: cancelled=%v command=%+v message=%q", cancelled, client.command, message)
	}
	m.cancel = nil
}

func TestDetachedExecutionUsesHostClient(t *testing.T) {
	w, _ := receiptTestWorkspace(t, "detached-execution")
	client := &mutationClient{}
	w.executionClient = client
	// A nil service would panic if execution fell back to the local writer.
	w.marshalExecute(t.Context(), w.marshalSession(), "", nil, "host-run", "codex")
	if _, ok := client.command.Operation.(control.MarshalExecute); !ok || client.command.TargetID != "host-run" {
		t.Fatalf("execution bypassed host: %+v", client.command)
	}
}

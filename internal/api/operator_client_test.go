package api

import (
	"context"
	"errors"
	"path/filepath"
	"testing"
	"time"

	"github.com/Zen1th53/marshal/internal/app"
	"github.com/Zen1th53/marshal/internal/app/control"
	"github.com/Zen1th53/marshal/internal/model"
)

func TestOperatorWireRejectsUnknownOperations(t *testing.T) {
	for _, operation := range []string{"run/pause", "run/resume", "run/stop", "task/retry", "marshal/plan", "marshal/amend", "marshal/approve", "marshal/use-plan", "marshal/close", "marshal/authorize-delivery", "marshal/execute", "marshal/resume", "marshal/stop", "marshal/run-action", "approval/decide", "chat/send"} {
		wire := OperatorCommand{RequestID: "request", IdempotencyKey: "key", TargetID: "target", Operation: operation}
		command, err := wire.Command()
		if err != nil || command.Operation.Name() != operation {
			t.Fatalf("%s: %+v %v", operation, command, err)
		}
	}
	for _, operation := range []string{"", "shell", "marshal/execute shell", "run/cancel"} {
		if _, err := (OperatorCommand{Operation: operation}).Command(); !errors.Is(err, model.ErrInvalid) {
			t.Fatalf("%q: %v", operation, err)
		}
	}
}

func TestOperatorExecutionObservationSurvivesClientReplacement(t *testing.T) {
	runtime, workerSocket := apiRuntime(t)
	host, err := app.NewExecutionHost(runtime)
	if err != nil {
		t.Fatal(err)
	}
	defer host.Shutdown(context.Background())
	// A missing run fails after admission. Its terminal failure must remain
	// observable without a terminal client retrying or creating another run.
	const runID = "missing&run=other"
	if err := host.BindMarshal(runID, runtime.Marshal()); err != nil {
		t.Fatal(err)
	}
	command := control.Command{RequestID: "admitted", IdempotencyKey: "admitted", TargetID: runID, Operation: control.MarshalExecute{}}
	if _, err := host.Submit(t.Context(), command); err != nil {
		t.Fatal(err)
	}
	socket := filepath.Join(filepath.Dir(workerSocket), "observe.sock")
	ctx, cancel := context.WithCancel(t.Context())
	done := make(chan error, 1)
	stopped := make(chan struct{})
	go func() { defer close(stopped); done <- NewConfinedOperatorServer(runtime, host, nil).Serve(ctx, socket) }()
	defer func() {
		cancel()
		<-stopped
		select {
		case err := <-done:
			if err != nil {
				t.Error(err)
			}
		default:
		}
	}()
	waitForSocket(t, socket, done)
	client := NewClient(socket)
	defer client.HTTP().CloseIdleConnections()
	deadline, stop := context.WithTimeout(t.Context(), 5*time.Second)
	defer stop()
	for {
		state, err := client.OperatorMarshalExecution(deadline, runID)
		if err != nil {
			t.Fatal(err)
		}
		if state.RunID != runID || state.RequestID != command.RequestID {
			t.Fatalf("wrong admission: %+v", state)
		}
		if !state.Running {
			if state.Error == "" {
				t.Fatal("missing run did not retain its failure")
			}
			receipt, err := client.OperatorReceipt(deadline, command.RequestID)
			if err != nil {
				t.Fatal(err)
			}
			if receipt.State == control.Failed {
				break
			}
		}
		select {
		case <-deadline.Done():
			t.Fatal(deadline.Err())
		case <-time.After(10 * time.Millisecond):
		}
	}
	client.HTTP().CloseIdleConnections()
	replacement := NewClient(socket)
	defer replacement.HTTP().CloseIdleConnections()
	state, err := replacement.OperatorMarshalExecution(t.Context(), "")
	if err != nil || state.RunID != runID || state.RequestID != command.RequestID || state.Running || state.Error == "" {
		t.Fatalf("replacement lost terminal execution: %+v %v", state, err)
	}
	if _, err := replacement.OperatorMarshalExecution(t.Context(), "unknown"); !errors.Is(err, model.ErrNotFound) {
		t.Fatalf("unknown execution selected latest: %v", err)
	}
	if receipt, err := replacement.OperatorReceipt(t.Context(), command.RequestID); err != nil || receipt.State != control.Failed {
		t.Fatalf("replacement lost failure receipt: %+v %v", receipt, err)
	}
}

func TestOperatorClientCannotTurnPeerUIDIntoAuthority(t *testing.T) {
	runtime, workerSocket := apiRuntime(t)
	host, err := app.NewExecutionHost(runtime)
	if err != nil {
		t.Fatal(err)
	}
	defer host.Shutdown(context.Background())
	socket := filepath.Join(filepath.Dir(workerSocket), "operator.sock")
	ctx, cancel := context.WithCancel(t.Context())
	done := make(chan error, 1)
	stopped := make(chan struct{})
	go func() { defer close(stopped); done <- NewConfinedOperatorServer(runtime, host, nil).Serve(ctx, socket) }()
	defer func() {
		cancel()
		<-stopped
		select {
		case err := <-done:
			if err != nil {
				t.Error(err)
			}
		default:
		}
	}()
	waitForSocket(t, socket, done)
	client := NewClient(socket)
	if _, err := client.OperatorSnapshot(t.Context(), ""); err != nil {
		t.Fatal(err)
	}
	for _, operation := range []string{"run/pause", "run/resume", "run/stop", "task/retry", "marshal/plan", "marshal/amend", "marshal/approve", "marshal/use-plan", "marshal/close", "marshal/authorize-delivery", "marshal/execute", "marshal/resume", "marshal/stop", "marshal/run-action", "approval/decide", "chat/send"} {
		_, err := client.OperatorSubmit(t.Context(), OperatorCommand{RequestID: "request", IdempotencyKey: "key", TargetID: "target", Operation: operation})
		if !errors.Is(err, model.ErrPolicyDenied) {
			t.Fatalf("%s: %v", operation, err)
		}
	}
}

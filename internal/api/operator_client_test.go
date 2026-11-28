package api

import (
	"context"
	"errors"
	"path/filepath"
	"testing"

	"github.com/Zen1th53/marshal/internal/app"
	"github.com/Zen1th53/marshal/internal/model"
)

func TestOperatorWireRejectsUnknownOperations(t *testing.T) {
	for _, operation := range []string{"run/pause", "run/resume", "run/stop", "task/retry"} {
		wire := OperatorCommand{RequestID: "request", IdempotencyKey: "key", TargetID: "target", Operation: operation}
		command, err := wire.Command()
		if err != nil || command.Operation.Name() != operation {
			t.Fatalf("%s: %+v %v", operation, command, err)
		}
	}
	for _, operation := range []string{"", "shell", "marshal/execute", "run/cancel"} {
		if _, err := (OperatorCommand{Operation: operation}).Command(); !errors.Is(err, model.ErrInvalid) {
			t.Fatalf("%q: %v", operation, err)
		}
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
	go func() { defer close(stopped); done <- NewOperatorServer(runtime, host).Serve(ctx, socket) }()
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
	for _, operation := range []string{"run/pause", "run/resume", "run/stop", "task/retry"} {
		_, err := client.OperatorSubmit(t.Context(), OperatorCommand{RequestID: "request", IdempotencyKey: "key", TargetID: "target", Operation: operation})
		if !errors.Is(err, model.ErrPolicyDenied) {
			t.Fatalf("%s: %v", operation, err)
		}
	}
}

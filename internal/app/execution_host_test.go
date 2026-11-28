package app

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"sync/atomic"
	"testing"
	"time"

	"github.com/Zen1th53/marshal/internal/app/control"
	"github.com/Zen1th53/marshal/internal/marshal"
	"github.com/Zen1th53/marshal/internal/marshal/driver"
	"github.com/Zen1th53/marshal/internal/model"
)

func executionHostFixture(t *testing.T) (*ExecutionHost, *MarshalService) {
	t.Helper()
	s, _ := marshalUserCloseFixture(t, 1)
	lock, err := acquireRuntimeOwner(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = lock.Close() })
	r := &Runtime{store: s.Store, ownerLock: lock}
	h, err := NewExecutionHost(r)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = h.Shutdown(context.Background()) })
	if _, err = s.StartPlanning(t.Context(), "run", "write file", marshal.Budget{}); err != nil {
		t.Fatal(err)
	}
	if _, err = s.Approve(t.Context(), "run"); err != nil {
		t.Fatal(err)
	}
	if err = h.BindMarshal("run", s); err != nil {
		t.Fatal(err)
	}
	return h, s
}
func awaitHostExecution(t *testing.T, h control.Client, running bool) control.MarshalExecutionState {
	t.Helper()
	deadline := time.After(15 * time.Second)
	sub, err := h.Subscribe(t.Context(), control.Cursor{})
	if err != nil {
		t.Fatal(err)
	}
	defer sub.Close()
	for {
		snap, err := h.Snapshot(t.Context(), control.MarshalExecution{ID: "run"})
		if err == nil && snap.MarshalExecution.Running == running && snap.MarshalExecution.Run.ExecutionID != "" {
			return snap.MarshalExecution
		}
		select {
		case <-sub.Events():
		case <-deadline:
			t.Fatal("execution did not reach expected state")
		}
	}
}
func TestExecutionHostDetachAndDuplicateAdmission(t *testing.T) {
	testExecutionHostDetachAndDuplicateAdmission(t, control.MarshalExecute{})
}

func TestExecutionHostResumeSurvivesDetach(t *testing.T) {
	testExecutionHostDetachAndDuplicateAdmission(t, control.MarshalResume{})
}

func testExecutionHostDetachAndDuplicateAdmission(t *testing.T, operation control.Operation) {
	t.Helper()
	h, s := executionHostFixture(t)
	started, release := make(chan struct{}), make(chan struct{})
	var calls atomic.Int32
	s.Drivers["worker"] = driver.Governed{Provider: "test", Run: func(ctx context.Context, req driver.Request) ([]marshal.CommandRecord, error) {
		calls.Add(1)
		close(started)
		select {
		case <-release:
		case <-ctx.Done():
			return nil, ctx.Err()
		}
		return nil, os.WriteFile(filepath.Join(req.Worktree, "a.txt"), []byte("done\n"), 0600)
	}}
	clientCtx, cancel := context.WithCancel(context.Background())
	sub, err := h.Subscribe(clientCtx, control.Cursor{})
	if err != nil {
		t.Fatal(err)
	}
	command := control.Command{RequestID: "start", IdempotencyKey: "start", TargetID: "run", Operation: operation}
	receipt, err := h.Submit(clientCtx, command)
	if err != nil {
		t.Fatal(err)
	}
	select {
	case <-started:
	case <-time.After(15 * time.Second):
		t.Fatal("worker did not start")
	}
	before := awaitHostExecution(t, h, true)
	cancel()
	sub.Close()
	if again, err := h.Submit(t.Context(), command); err != nil || again != receipt {
		t.Fatalf("duplicate receipt: %+v %v", again, err)
	}
	command.RequestID = "replacement"
	command.IdempotencyKey = "replacement"
	if again, err := h.Submit(t.Context(), command); err != nil || again.RequestID != receipt.RequestID {
		t.Fatalf("replacement admission: %+v %v", again, err)
	}
	after := awaitHostExecution(t, h, true)
	if before.Run.ExecutionID != after.Run.ExecutionID {
		t.Fatal("detach replaced execution")
	}
	// Client mutation cannot change host observations.
	after.Run.Tasks[0].Title = "mutated"
	if got := awaitHostExecution(t, h, true); got.Run.Tasks[0].Title == "mutated" {
		t.Fatal("snapshot aliases host")
	}
	close(release)
	final := awaitHostExecution(t, h, false)
	if final.Error != "" {
		t.Fatal(final.Error)
	}
	saved, err := s.Snapshot(t.Context(), "run")
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(saved, final.Run) {
		t.Fatal("host final observation differs from saved run")
	}
	if calls.Load() != 1 || final.Run.ExecutionID != before.Run.ExecutionID {
		t.Fatalf("dispatches=%d execution=%s", calls.Load(), final.Run.ExecutionID)
	}

	if err := h.Shutdown(t.Context()); err != nil {
		t.Fatal(err)
	}
	replacement, err := NewExecutionHost(h.runtime)
	if err != nil {
		t.Fatal(err)
	}
	defer replacement.Shutdown(context.Background())
	durable, err := replacement.Receipt(t.Context(), "start")
	if err != nil || durable.State != control.Completed {
		t.Fatalf("durable receipt: %+v %v", durable, err)
	}
	command.RequestID = "start"
	command.IdempotencyKey = "start"
	if replay, err := replacement.Submit(t.Context(), command); err != nil || replay != durable {
		t.Fatalf("durable replay: %+v %v", replay, err)
	}
	if calls.Load() != 1 {
		t.Fatal("receipt replay dispatched a worker")
	}
}
func TestExecutionHostStopDuringExecute(t *testing.T) {
	h, s := executionHostFixture(t)
	started := make(chan struct{})
	s.Drivers["worker"] = driver.Governed{Provider: "test", Run: func(ctx context.Context, _ driver.Request) ([]marshal.CommandRecord, error) {
		close(started)
		<-ctx.Done()
		return nil, ctx.Err()
	}}
	_, err := h.Submit(t.Context(), control.Command{RequestID: "start", IdempotencyKey: "start", TargetID: "run", Operation: control.MarshalExecute{}})
	if err != nil {
		t.Fatal(err)
	}
	select {
	case <-started:
	case <-time.After(15 * time.Second):
		t.Fatal("worker did not start")
	}
	_, err = h.Submit(t.Context(), control.Command{RequestID: "stop", IdempotencyKey: "stop", TargetID: "run", Operation: control.MarshalStop{}})
	if err != nil {
		t.Fatal(err)
	}
	state := awaitHostExecution(t, h, false)
	if state.Error == "" {
		t.Fatal("stop was not reported")
	}
}
func TestExecutionHostRequiresLifecycleOwnership(t *testing.T) {
	if _, err := NewExecutionHost(&Runtime{}); !errors.Is(err, ErrRuntimeOwned) {
		t.Fatalf("nonowner: %v", err)
	}
	h, _ := executionHostFixture(t)
	if _, err := NewExecutionHost(h.runtime); !errors.Is(err, model.ErrConflict) {
		t.Fatalf("duplicate host: %v", err)
	}
	if err := h.Shutdown(t.Context()); err != nil {
		t.Fatal(err)
	}
	if _, err := h.Submit(t.Context(), control.Command{RequestID: "start", IdempotencyKey: "start", TargetID: "run", Operation: control.MarshalExecute{}}); !errors.Is(err, os.ErrClosed) {
		t.Fatalf("shutdown admission: %v", err)
	}
	if _, err := h.Receipt(t.Context(), "missing"); !errors.Is(err, model.ErrNotFound) {
		t.Fatal(err)
	}
}

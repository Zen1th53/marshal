//go:build !governed

package app

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/Zen1th53/marshal/internal/marshal"
)

// A run whose delivery waits for the owner's Accept says so through
// OwnerWait, and once its execution is stopped it closes without delivering:
// the run is closed and marked not delivered, the target branch stays where
// it was, the integration branch keeps the merged work, nothing of the run
// stays live, and a later close is refused as already closed.
func TestCloseRunWaitingForArchitectureAccept(t *testing.T) {
	r, s, main := closeFixtureUntil(t, true)
	r.layout.Worktrees = s.Worktrees
	allowStoreToUseAPI(t, r, false, "forbid")
	const id = "run-arch"
	run, rev, err := s.load(t.Context(), id)
	if err != nil {
		t.Fatal(err)
	}
	run.Settings.AcceptanceMode = marshal.AcceptMarshal
	run.CloseAuthorization = closeAuthorization(run, "user")
	if err := s.save(t.Context(), id, run, rev); err != nil {
		t.Fatal(err)
	}
	if w := s.OwnerWait(id); w.Waiting() {
		t.Fatalf("an idle run reports an owner wait: %+v", w)
	}
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()
	result := make(chan error, 1)
	waiting := make(chan struct{}, 1)
	go func() {
		_, err := s.Execute(ctx, id, MarshalTaskBrief, func(run marshal.Run) {
			if strings.HasPrefix(run.ArchitectureProgress, "Review and Accept revision ") {
				select {
				case waiting <- struct{}{}:
				default:
				}
			}
		})
		result <- err
	}()
	select {
	case <-waiting:
	case err := <-result:
		t.Fatalf("run stopped before the owner could Accept: %v", err)
	case <-ctx.Done():
		t.Fatal("no revision reached the review state")
	}
	pending, found, err := r.store.ReadPendingProjectContract(ctx, r.ProjectContractBinding(), "")
	if err != nil || !found {
		t.Fatalf("no pending revision: %t %v", found, err)
	}
	deadline := time.Now().Add(5 * time.Second)
	for !s.OwnerWait(id).Waiting() && time.Now().Before(deadline) {
		time.Sleep(10 * time.Millisecond)
	}
	w := s.OwnerWait(id)
	if w.Kind != "architecture" || w.Revision != pending.Revision {
		t.Fatalf("owner wait = %+v, want the Accept of revision %d", w, pending.Revision)
	}
	// Since 0.9.2 the architecture is accepted on the Web Board; `a` opens it.
	if line := w.Line(); !strings.Contains(line, "Accept the architecture") || !strings.Contains(line, "press a on the Board") || !strings.Contains(line, "Accept in the Web Board") {
		t.Fatalf("owner wait line: %q", line)
	}
	if _, _, err := s.CloseUndelivered(t.Context(), id); err == nil {
		t.Fatal("a run still executing must not close")
	}
	// The TUI stops the execution first (the owner's confirmed close).
	cancel()
	select {
	case err := <-result:
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("stopped execution returned %v", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("the waiting execution did not stop")
	}
	if w := s.OwnerWait(id); w.Waiting() {
		t.Fatalf("a stopped execution still reports an owner wait: %+v", w)
	}
	integration, target, err := s.CloseUndelivered(t.Context(), id)
	if err != nil {
		t.Fatalf("close the waiting run: %v", err)
	}
	if !strings.Contains(integration, "integration") || target == "" {
		t.Fatalf("close names %q and %q", integration, target)
	}
	closed, _, err := s.load(t.Context(), id)
	if err != nil {
		t.Fatal(err)
	}
	if closed.State != marshal.Closed || closed.Pause != nil || closed.DeliveryKind != DeliveryNotDelivered || closed.Operation != nil {
		t.Fatalf("run after close: state %s pause %+v delivery %q operation %+v", closed.State, closed.Pause, closed.DeliveryKind, closed.Operation)
	}
	for _, task := range closed.Tasks {
		if s.dispatchLive(id, task.PlanTaskID) {
			t.Fatalf("task %s is still live after close", task.PlanTaskID)
		}
	}
	if s.ActiveExecution(id) != "" {
		t.Fatal("the closed run still has an execution")
	}
	if head := gitTest(t, s.Repository, "rev-parse", "refs/heads/main"); head != main {
		t.Fatalf("closing without delivery moved the target: %s", head)
	}
	if gitTest(t, s.Repository, "rev-parse", "--verify", "refs/heads/"+integration) == "" {
		t.Fatal("the integration branch must keep the merged work")
	}
	if _, _, err := s.CloseUndelivered(t.Context(), id); err == nil || !strings.Contains(err.Error(), "already closed") {
		t.Fatalf("second close: %v", err)
	}
}

// A run stopped before delivery (nothing drives it, no worker is live)
// closes without delivering; a run with a live worker is refused.
func TestCloseUndeliveredStoppedRun(t *testing.T) {
	_, s, _ := closeFixtureUntil(t, false)
	const id = "run-arch"
	main := gitTest(t, s.Repository, "rev-parse", "refs/heads/main")
	run, rev, err := s.load(t.Context(), id)
	if err != nil {
		t.Fatal(err)
	}
	if len(run.Tasks) == 0 {
		t.Fatal("fixture has no task")
	}
	run.State = marshal.Merging
	run.Pause = nil
	if err := s.save(t.Context(), id, run, rev); err != nil {
		t.Fatal(err)
	}
	s.markDispatchLive(id, []MarshalDispatch{{TaskID: run.Tasks[0].PlanTaskID}})
	if _, _, err := s.CloseUndelivered(t.Context(), id); err == nil || !strings.Contains(err.Error(), "still running") {
		t.Fatalf("a live worker must block the close: %v", err)
	}
	s.clearDispatchLive(id, run.Tasks[0].PlanTaskID)
	if _, _, err := s.CloseUndelivered(t.Context(), id); err != nil {
		t.Fatalf("close the stopped run: %v", err)
	}
	closed, _, _ := s.load(t.Context(), id)
	if closed.State != marshal.Closed || closed.DeliveryKind != DeliveryNotDelivered {
		t.Fatalf("run after close: %s %q", closed.State, closed.DeliveryKind)
	}
	if head := gitTest(t, s.Repository, "rev-parse", "refs/heads/main"); head != main {
		t.Fatalf("closing without delivery moved the target: %s", head)
	}
}

//go:build !governed

package execution

import (
	"context"
	"os"
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"
)

// stoppedLane opens task-1's lane, starts its worker and stops the run while
// the worker has half-written work.
func stoppedLane(t *testing.T) (e *Engine, parentID string, lane *ExecutionRun, base, kept string) {
	t.Helper()
	e, parent, base := laneFixture(t)
	started := make(chan string, 1)
	e.RegisterHarness(NewMockHarness("mock", func(ctx context.Context, task TaskExecution, _ ConstraintPackage, path string) (TaskResult, error) {
		if err := os.WriteFile(filepath.Join(path, task.TargetFiles[0]), []byte("half"), 0600); err != nil {
			return TaskResult{}, err
		}
		started <- filepath.Join(path, task.TargetFiles[0])
		<-ctx.Done()
		return TaskResult{TaskID: task.TaskID}, ctx.Err()
	}))
	lane, err := e.OpenTaskLane(t.Context(), parent.RunID, "task-1", base)
	if err != nil {
		t.Fatal(err)
	}
	ended := make(chan struct{})
	go func() {
		defer close(ended)
		_, _ = e.ExecuteTaskBound(context.WithoutCancel(t.Context()), lane.RunID, "task-1", base)
	}()
	select {
	case kept = <-started:
	case <-time.After(20 * time.Second):
		t.Fatal("the worker did not start")
	}
	for {
		current := mustRun(t, e, parent.RunID)
		if _, err = e.ControlRun(t.Context(), parent.RunID, "interrupt", current.Version); err == nil {
			break
		}
	}
	select {
	case <-ended:
	case <-time.After(20 * time.Second):
		t.Fatal("the worker did not stop")
	}
	return e, parent.RunID, lane, base, kept
}

func resumeRun(t *testing.T, e *Engine, id string) {
	t.Helper()
	if _, err := e.ControlRun(t.Context(), id, "resume", mustRun(t, e, id).Version); err != nil {
		t.Fatalf("resume %s: %v", id, err)
	}
}

// After a stop, the next attempt of the task opens whether or not Continue
// made the stopped lane ready first. The stopped attempt closes with its
// work kept.
func TestExtremeTaskLaneAfterAStoppedAttemptOpens(t *testing.T) {
	for _, c := range []struct {
		name  string
		ready bool
	}{{"lane made ready by Continue", true}, {"lane still paused", false}} {
		t.Run(c.name, func(t *testing.T) {
			e, parentID, stopped, base, kept := stoppedLane(t)
			resumeRun(t, e, parentID)
			if c.ready {
				resumeRun(t, e, stopped.RunID)
			}
			next, err := e.OpenTaskLaneRework(t.Context(), parentID, "task-1", base, 1)
			if err != nil {
				t.Fatalf("the next attempt was refused: %v", err)
			}
			if lane := mustRun(t, e, stopped.RunID); lane.State != RunPaused || lane.StoppedByOperator {
				t.Fatalf("the stopped attempt did not close: %s stopped=%v", lane.State, lane.StoppedByOperator)
			}
			registerWritingHarness(e)
			executeLane(t, e, next, base)
			if body, err := os.ReadFile(kept); err != nil || string(body) != "half" {
				t.Fatalf("the stopped work is gone: %q %v", body, err)
			}
		})
	}
}

// A stop can land while a task is still being prepared: its lane is running or
// paused, but no worker started. That is no attempt of the worker, and the
// next lane of the task opens and finishes it.
func TestExtremeTaskLaneStoppedBeforeItsWorkerStartedOpensAgain(t *testing.T) {
	for state, want := range map[RunState]IdleAttempt{RunReady: IdleAttemptReady, RunPaused: IdleAttemptReady, RunRunning: IdleAttemptCrashed} {
		t.Run(string(state), func(t *testing.T) {
			e, parent, base := laneFixture(t)
			registerWritingHarness(e)
			lane, err := e.OpenTaskLane(t.Context(), parent.RunID, "task-1", base)
			if err != nil {
				t.Fatal(err)
			}
			prepared := mustRun(t, e, lane.RunID)
			task := prepared.Tasks["task-1"]
			task.WorktreePath, task.BaseCommit = t.TempDir(), base
			prepared.Tasks["task-1"], prepared.State = task, state
			if err := e.store.UpdateRun(t.Context(), prepared); err != nil {
				t.Fatal(err)
			}
			if got, err := e.IdleTaskAttempt(t.Context(), lane.RunID, "task-1"); err != nil || got != want {
				t.Fatalf("the attempt is %d, want %d: %v", got, want, err)
			}
			next, err := e.OpenTaskLaneRework(t.Context(), parent.RunID, "task-1", base, 1)
			if err != nil {
				t.Fatalf("the next attempt was refused: %v", err)
			}
			executeLane(t, e, next, base)
			if got, err := e.IdleTaskAttempt(t.Context(), next.RunID, "task-1"); err != nil || got != IdleAttemptCompleted {
				t.Fatalf("the finished attempt is %d: %v", got, err)
			}
		})
	}
}

// A task without a lane starts in the run itself. Only a start that nothing
// ended in order counts as cut off by a crash.
func TestStartCutOffWithoutALaneGoesOn(t *testing.T) {
	for _, c := range []struct {
		state    RunState
		selected string
		approval string
		want     IdleAttempt
	}{
		{RunRunning, "task-1", "", IdleAttemptReadyCrashed},
		{RunPaused, "task-1", "", IdleAttemptReady},
		{RunRunning, "task-2", "", IdleAttemptReady},
		{RunRunning, "task-1", "approval-1", IdleAttemptReady},
	} {
		e, parent, _ := laneFixture(t)
		run := mustRun(t, e, parent.RunID)
		task := run.Tasks["task-1"]
		task.ApprovalID = c.approval
		run.Tasks["task-1"], run.State, run.SelectedTask = task, c.state, c.selected
		if err := e.store.UpdateRun(t.Context(), run); err != nil {
			t.Fatal(err)
		}
		if got, err := e.IdleTaskAttempt(t.Context(), run.RunID, "task-1"); err != nil || got != c.want {
			t.Errorf("%+v: the attempt is %d: %v", c, got, err)
		}
	}
}

// laneConflictStore refuses a lane's next writes once as if the lane had
// saved its own progress in between.
type laneConflictStore struct {
	RunStore
	lane  string
	armed atomic.Bool
}

func (s *laneConflictStore) UpdateRun(ctx context.Context, run ExecutionRun) error {
	if run.RunID == s.lane && run.State == RunPaused && s.armed.CompareAndSwap(true, false) {
		return ErrRunConflict
	}
	return s.RunStore.UpdateRun(ctx, run)
}

// Stop reaches a lane that saves its progress in the same moment.
func TestExtremeStopReachesALaneThatSavesMeanwhile(t *testing.T) {
	e, parent, base := laneFixture(t)
	lane, err := e.OpenTaskLane(t.Context(), parent.RunID, "task-1", base)
	if err != nil {
		t.Fatal(err)
	}
	for _, id := range []string{parent.RunID, lane.RunID} {
		run := mustRun(t, e, id)
		run.State = RunRunning
		if err := e.store.UpdateRun(t.Context(), run); err != nil {
			t.Fatal(err)
		}
	}
	store := &laneConflictStore{RunStore: e.store, lane: lane.RunID}
	store.armed.Store(true)
	e.store = store
	if _, err := e.ControlRun(t.Context(), parent.RunID, "interrupt", mustRun(t, e, parent.RunID).Version); err != nil {
		t.Fatalf("Stop failed: %v", err)
	}
	if store.armed.Load() {
		t.Fatal("the lane's conflict did not happen")
	}
	if got := mustRun(t, e, lane.RunID); got.State != RunPaused || !got.StoppedByOperator {
		t.Fatalf("the lane went on: %s stopped=%v", got.State, got.StoppedByOperator)
	}
}

// A stop that lands as the worker finishes does not lose the finished work:
// it is recorded, not booked as a failure.
func TestExtremeStopWhileTheResultIsRecordedKeepsIt(t *testing.T) {
	e, parent, base := laneFixture(t)
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	e.RegisterHarness(NewMockHarness("mock", func(_ context.Context, task TaskExecution, _ ConstraintPackage, path string) (TaskResult, error) {
		if err := os.WriteFile(filepath.Join(path, task.TargetFiles[0]), []byte("done"), 0600); err != nil {
			return TaskResult{}, err
		}
		cancel()
		return TaskResult{TaskID: task.TaskID, Success: true}, nil
	}))
	lane, err := e.OpenTaskLane(t.Context(), parent.RunID, "task-1", base)
	if err != nil {
		t.Fatal(err)
	}
	_, _ = e.ExecuteTaskBound(ctx, lane.RunID, "task-1", base)
	if task := mustRun(t, e, lane.RunID).Tasks["task-1"]; task.State != TaskCompletedPendingVerify || task.ResultCommit == "" {
		t.Fatalf("the finished work is %s, commit %q: %s", task.State, task.ResultCommit, task.LastFailureReason)
	}
}

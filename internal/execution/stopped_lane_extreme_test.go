//go:build !governed

package execution

import (
	"context"
	"os"
	"path/filepath"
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

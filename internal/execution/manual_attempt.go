package execution

import (
	"context"
	"fmt"
	"path/filepath"

	"github.com/Zen1th53/marshal/internal/statepath"
)

type manualTaskAttemptKey struct{}

// WithManualTaskAttempt binds a governed Manual build to its owner attempt.
func WithManualTaskAttempt(ctx context.Context, id string) context.Context {
	return context.WithValue(ctx, manualTaskAttemptKey{}, id)
}

func manualTaskAttempt(ctx context.Context) string {
	id, _ := ctx.Value(manualTaskAttemptKey{}).(string)
	return id
}

// SettleInterruptedManualTask retires the selected worker attempt before
// Marshal makes a stopped build available again.
func (e *Engine) SettleInterruptedManualTask(ctx context.Context, runID, taskID, attemptID string, restart bool, keep func(string) error) error {
	e.operationMu.Lock()
	defer e.operationMu.Unlock()
	if _, active := e.activeRuns[runID]; active {
		return fmt.Errorf("%w: run %s is already executing", ErrRunConflict, runID)
	}
	run, err := e.store.GetRun(ctx, runID)
	if err != nil {
		return err
	}
	task, ok := run.Tasks[taskID]
	switch task.State {
	case TaskRunning, TaskFailed:
		// A crash can leave the worker recorded as running. A failure is
		// retryable here only when the exact Manual attempt was interrupted.
	default:
		return nil
	}
	if !ok || attemptID == "" || task.ManualAttemptID != attemptID || run.SelectedTask != taskID ||
		run.ParentRunID != "" || run.Delivery != DeliveryPreserveBranch || task.NativeTurn != nil ||
		(run.State != RunRunning && run.State != RunPaused && run.State != RunFailed) {
		return fmt.Errorf("%w: cannot settle the interrupted Manual task %s", ErrRunConflict, taskID)
	}
	if task.State == TaskFailed {
		if len(run.Failures) == 0 {
			return fmt.Errorf("%w: missing interruption for Manual task %s", ErrRunConflict, taskID)
		}
		failure := run.Failures[len(run.Failures)-1]
		if failure.TaskID != taskID || failure.Stage != "EXECUTE" || failure.Reason != task.LastFailureReason || !failure.Recoverable {
			return fmt.Errorf("%w: task %s did not record a retryable interruption", ErrRunConflict, taskID)
		}
	}
	if restart && task.WorktreePath != "" {
		request := taskBranchRequest(run, task)
		expected, err := filepath.Abs(filepath.Join(e.cfg.ProjectRoot, statepath.DirName, "branches", request.TaskID))
		bound, boundErr := filepath.Abs(task.WorktreePath)
		if err != nil || boundErr != nil || expected != bound {
			return fmt.Errorf("%w: interrupted Manual worktree path differs", ErrRunConflict)
		}
		// A task row does not prove that a worker from the old owner has
		// exited. Keep its checkout and allocate a new one for the retry.
		path, err := e.branchManager().RetireInterrupted(ctx, request, false)
		if err != nil {
			return err
		}
		if err := keep(path); err != nil {
			return err
		}
	}
	return e.requeueInterruptedTask(ctx, run, task, "Manual worker interrupted")
}

// RequeueEndedManualTask makes a task whose worker attempt is over available
// again. A failed attempt stays recorded in the run's failures. A completed
// attempt is retired only when the caller says its result was not taken over
// or was sent back; its branch and checkout stay where they are. The new
// attempt asks for its own approval: an earlier one never carries over.
func (e *Engine) RequeueEndedManualTask(ctx context.Context, runID, taskID string, completed bool) error {
	e.operationMu.Lock()
	defer e.operationMu.Unlock()
	if _, active := e.activeRuns[runID]; active {
		return fmt.Errorf("%w: run %s is already executing", ErrRunConflict, runID)
	}
	run, err := e.store.GetRun(ctx, runID)
	if err != nil {
		return err
	}
	task, ok := run.Tasks[taskID]
	switch {
	case !ok:
		return fmt.Errorf("%w: run %s has no task %s", ErrRunConflict, runID, taskID)
	case task.State == TaskFailed, task.State == TaskRunning, completed && task.State == TaskCompletedPendingVerify:
	default:
		return nil
	}
	if run.ParentRunID != "" || run.Delivery != DeliveryPreserveBranch || task.NativeTurn != nil || run.RetainedMerges[taskID] != "" ||
		(run.State != RunRunning && run.State != RunPaused && run.State != RunFailed && run.State != RunDonePendingVerification) {
		return fmt.Errorf("%w: cannot make task %s available again", ErrRunConflict, taskID)
	}
	task.BaseCommit, task.ResultCommit = "", ""
	task.Alignment, task.RebuildReplay = nil, nil
	task.OutputArtifacts, task.CheckpointsBefore = nil, nil
	task.LastFingerprint = ""
	return e.requeueInterruptedTask(ctx, run, task, "Manual worker attempt ended")
}

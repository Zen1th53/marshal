package execution

import (
	"context"
	"fmt"
	"time"

	"github.com/Zen1th53/marshal/internal/model"
)

// TaskInterruption returns the code from the selected task's latest failure.
func (run ExecutionRun) TaskInterruption(taskID string) model.WorkerInterruption {
	if task := run.Tasks[taskID]; task.State == TaskFailed {
		for i := len(run.Failures) - 1; i >= 0; i-- {
			f := run.Failures[i]
			if f.TaskID != taskID {
				continue
			}
			if f.Stage == "EXECUTE" && f.Reason == task.LastFailureReason {
				return f.Interruption
			}
			break
		}
	}
	return 0
}

// RequeueInterruptedTask retires a serial Process 05 attempt before the
// Marshal writer dispatches its replacement through normal admission.
func (e *Engine) RequeueInterruptedTask(ctx context.Context, runID, taskID, base string, cause model.WorkerInterruption) error {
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
	if ok && (task.State == TaskPending || task.State == TaskReady) && !run.State.IsTerminal() {
		// A replacement can be reserved before the worker is actually started.
		return nil
	}
	if !ok || cause.Code() == "" || run.SelectedTask != taskID || task.BaseCommit != base ||
		run.ParentRunID != "" || run.Delivery != DeliveryPreserveBranch || run.StoppedByOperator || task.NativeTurn != nil ||
		!(task.State == TaskFailed && run.TaskInterruption(taskID) == cause ||
			task.State == TaskRunning && (cause == model.LostSession || cause == model.MachineSleep)) {
		return fmt.Errorf("%w: task %s has no matching interrupted Process 05 attempt", ErrRunConflict, taskID)
	}
	return e.requeueInterruptedTask(ctx, run, task, "Worker interrupted")
}

// RequeueDependencyReturn retires the completed serial attempt named by a
// recorded Marshal dependency return. Execution still takes the normal
// admission, approval, worktree, budget and evidence paths for the new attempt.
func (e *Engine) RequeueDependencyReturn(ctx context.Context, runID, taskID, result, base string) error {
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
	if !ok || result == "" || base == "" || run.ParentRunID != "" || len(run.TaskLanes) != 0 ||
		run.Delivery != DeliveryPreserveBranch || run.StoppedByOperator || run.RetainedMerges[taskID] != "" {
		return fmt.Errorf("%w: task %s has no serial Process 05 attempt to rebuild", ErrRunConflict, taskID)
	}
	if task.DependencyReturnCommit == result && task.BaseCommit == base &&
		(task.State == TaskPending || task.State == TaskReady || task.State == TaskNeedsApproval) {
		return nil
	}
	if (run.State != RunPaused && run.State != RunDonePendingVerification) ||
		task.State != TaskCompletedPendingVerify || task.ResultCommit != result || task.Attempts == 0 {
		return fmt.Errorf("%w: task %s has no matching completed Process 05 attempt", ErrRunConflict, taskID)
	}
	task.DependencyReturnCommit = result
	task.BaseCommit, task.ResultCommit = base, ""
	task.Alignment, task.RebuildReplay, task.NativeTurn = nil, nil, nil
	task.OutputArtifacts, task.CheckpointsBefore = nil, nil
	task.LastFingerprint = ""
	return e.requeueInterruptedTask(ctx, run, task, "Hand-in returned for a merged dependency")
}

func (e *Engine) requeueInterruptedTask(ctx context.Context, run ExecutionRun, task TaskExecution, reason string) error {
	now := time.Now().UTC()
	if task.ApprovalID != "" {
		if _, _, err := e.approvals.CloseApproval(task.ApprovalID, reason, now); err != nil {
			return err
		}
	}
	task.State = TaskPending
	task.ApprovalRequired = true
	if task.WorktreePath != "" {
		task.LastWorktree = task.WorktreePath
	}
	task.ApprovalID, task.LeaseID, task.WorktreePath = "", "", ""
	task.StartedAt, task.CompletedAt = nil, nil
	task.CollectedEvidence = nil
	task.LastFailureReason, task.ManualAttemptID = "", ""
	task.InterruptedAttempt = task.Attempts
	task.UpdatedAt = now
	run.Tasks[task.TaskID] = task
	run.State, run.CurrentPhase, run.SelectedTask = RunPaused, PhasePaused, ""
	run.EndedAt = nil
	return e.persistRun(ctx, &run)
}

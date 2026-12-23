package execution

import (
	"context"
	"fmt"
	"time"
)

// RunControlResult is the run after a control request and whether its
// executor has settled. A pause or cancel is recorded at once, but a task
// already in a provider turn finishes that turn first: until the executor
// returns, the run is still settling.
type RunControlResult struct {
	Run       ExecutionRun
	Executing bool
}

// ControlRun records pause, interrupt, resume or cancel on the exact run version the
// operator saw. The execution loop re-reads the run at every task boundary
// and stops dispatching once it is no longer RUNNING, so pause and cancel
// take effect there; resume validates the goal binding again before the run
// may dispatch. Interrupt also cancels the active turn's supervised context.
func (e *Engine) ControlRun(ctx context.Context, runID, operation string, expectedVersion int64) (RunControlResult, error) {
	e.operationMu.Lock()
	defer e.operationMu.Unlock()
	return e.controlRunLocked(ctx, runID, operation, expectedVersion)
}

// controlRunLocked is ControlRun for a caller already holding operationMu,
// such as a parent run controlling its task lanes.
func (e *Engine) controlRunLocked(ctx context.Context, runID, operation string, expectedVersion int64) (RunControlResult, error) {
	run, err := e.store.GetRun(ctx, runID)
	if err != nil {
		return RunControlResult{}, err
	}
	if run.Version != expectedVersion {
		return RunControlResult{}, fmt.Errorf("%w: run %s moved from version %d to %d", ErrRunConflict, runID, expectedVersion, run.Version)
	}
	now := time.Now().UTC()
	switch operation {
	case "pause":
		err = run.Pause(now)
	case "interrupt":
		if run.State != RunRunning {
			return RunControlResult{}, ErrRunConflict
		}
		err = run.Pause(now)
		run.StoppedByOperator = true
	case "resume":
		stopped := run.StoppedByOperator
		_, executing := e.activeRuns[runID]
		executing = executing || e.taskLanesExecuting(runID)
		if stopped && executing {
			return RunControlResult{}, fmt.Errorf("%w: workers are still stopping", ErrRunConflict)
		}
		// A completed run with no executor resumes only to settle for
		// verification. Dispatch still requires the active Goal revision.
		if err = e.validateRunGoal(ctx, run, executing || !workComplete(run)); err == nil {
			err = run.Resume(now)
		}
		if err == nil && stopped {
			for id, task := range run.Tasks {
				// Stop may have won the final CAS before the worker
				// recorded its interruption. Preserve native approval
				// bindings and make only the interrupted task ready again.
				if task.State == TaskRunning && task.NativeTurn == nil {
					task.State, task.StartedAt, task.LeaseID = TaskPending, nil, ""
					if run.Delivery == DeliveryPreserveBranch && task.CanonicalTaskID != "" {
						task.InterruptedAttempt = task.Attempts
					}
					run.Tasks[id] = task
				}
			}
			if run.ParentRunID != "" && !workComplete(run) {
				// The Marshal reopens this exact lane before starting
				// its bound task. Ready keeps it distinct from an
				// orphaned running lane.
				run.State, run.CurrentPhase = RunReady, PhaseScheduling
			}
		}
	case "cancel":
		if run.State.IsTerminal() {
			err = fmt.Errorf("%w: run %s is already %s", ErrInvalidStateTransition, runID, run.State)
		} else {
			err = run.Cancel(now)
		}
	default:
		err = fmt.Errorf("%w: unknown run control %q", ErrRunInvalid, operation)
	}
	if err != nil {
		return RunControlResult{}, err
	}
	if err := e.persistRun(ctx, &run); err != nil {
		return RunControlResult{}, err
	}
	if operation == "interrupt" {
		e.interruptTurnLocked(runID)
	}
	if err := e.controlTaskLanes(ctx, run, operation); err != nil {
		// operationMu is held here: read the executors directly, as below,
		// not through IsExecuting, which takes it again.
		_, executing := e.activeRuns[runID]
		return RunControlResult{Run: run, Executing: executing || e.taskLanesExecuting(runID)}, err
	}
	if operation == "cancel" {
		if cancel := e.turnCancels[runID]; cancel != nil {
			cancel()
		}
	}
	_, _ = e.journal.Append(JournalEvent{RunID: runID, Actor: "MARSHAL_ENGINE", EventType: "RUN_CONTROL_" + operation, Summary: "operator requested " + operation})
	// A parent run is still executing while any of its task lanes is.
	_, executing := e.activeRuns[runID]
	executing = executing || e.taskLanesExecuting(runID)
	if operation == "resume" && !executing && workComplete(run) {
		// Its last task finished while it was paused and no executor is
		// left to end it: it ends now as the execution loop ends a run.
		if err := e.completePendingVerification(ctx, &run); err != nil {
			return RunControlResult{Run: run}, err
		}
	}
	return RunControlResult{Run: run, Executing: executing}, nil
}

// workComplete reports whether every task of run completed pending
// verification: its own tasks, or for a task lane parent the task of every
// lane, as the parent's lane summary records it.
func workComplete(run ExecutionRun) bool {
	if len(run.Tasks) == 0 {
		return false
	}
	if len(run.TaskLanes) > 0 && len(run.TaskLanes) != len(run.Tasks) {
		return false
	}
	for id, task := range run.Tasks {
		state := task.State
		if len(run.TaskLanes) > 0 {
			state = run.TaskLaneStates[id]
		}
		if state != TaskCompletedPendingVerify {
			return false
		}
	}
	return true
}

// SettleCompletedRun ends a run whose every task completed but that no
// executor owns any more and that is not done: one paused while its last
// task's turn ran (the turn finishes, the run stays paused) and never
// resumed, or one resumed just as its executor returned. A paused run is
// resumed and a running one completed, through the same transitions as an
// operator resume and the execution loop. It reports whether the run
// changed; any other run is left as it is.
func (e *Engine) SettleCompletedRun(ctx context.Context, runID string) (bool, error) {
	e.operationMu.Lock()
	defer e.operationMu.Unlock()
	if _, active := e.activeRuns[runID]; active || e.taskLanesExecuting(runID) {
		return false, nil
	}
	run, err := e.store.GetRun(ctx, runID)
	if err != nil {
		return false, err
	}
	if run.StoppedByOperator || (run.State != RunPaused && run.State != RunRunning) || !workComplete(run) {
		return false, nil
	}
	if run.State == RunPaused {
		_, err = e.controlRunLocked(ctx, runID, "resume", run.Version)
		return err == nil, err
	}
	return true, e.completePendingVerification(ctx, &run)
}

// OwnerStoppedTask reports whether taskID's last attempt in runID ended
// without a result because the owner stopped the run while its worker ran.
// It holds before Continue resumes the run and after: only a stop leaves a
// waiting task that carries the number of its interrupted attempt.
func (e *Engine) OwnerStoppedTask(ctx context.Context, runID, taskID string) (bool, error) {
	e.operationMu.Lock()
	defer e.operationMu.Unlock()
	if _, active := e.activeRuns[runID]; active {
		return false, nil
	}
	run, err := e.store.GetRun(ctx, runID)
	if err != nil {
		return false, err
	}
	task, ok := run.Tasks[taskID]
	if !ok || task.Attempts == 0 || run.State.IsTerminal() {
		return false, nil
	}
	switch task.State {
	case TaskPending, TaskReady:
		return run.StoppedByOperator || task.InterruptedAttempt == task.Attempts, nil
	case TaskRunning:
		// Stop won the last write before the worker recorded its end.
		return run.StoppedByOperator, nil
	}
	return false, nil
}

// IdleAttempt is what a task attempt that no executor owns can still do.
type IdleAttempt int

const (
	// IdleAttemptOther: none of the below, its own recovery applies.
	IdleAttemptOther IdleAttempt = iota
	// IdleAttemptReady: no worker started, and the attempt can go on as it is:
	// it was being prepared, or waits for its approval.
	IdleAttemptReady
	// IdleAttemptCutOff: no worker started, but the lane is still marked
	// stopped by the owner, so only a next attempt can go on.
	IdleAttemptCutOff
	// IdleAttemptCrashed: the same, but the lane is recorded as running and
	// nobody stopped it: Marshal ended while it started the worker.
	IdleAttemptCrashed
	// IdleAttemptReadyCrashed: Marshal ended while it started the worker, and
	// the attempt can go on as it is: the task has no lane of its own.
	IdleAttemptReadyCrashed
	// IdleAttemptCompleted: the worker finished and its result is committed.
	IdleAttemptCompleted
)

// IdleTaskAttempt reports what taskID's attempt in runID left when the run
// stopped.
func (e *Engine) IdleTaskAttempt(ctx context.Context, runID, taskID string) (IdleAttempt, error) {
	e.operationMu.Lock()
	defer e.operationMu.Unlock()
	if _, active := e.activeRuns[runID]; active {
		return IdleAttemptOther, nil
	}
	run, err := e.store.GetRun(ctx, runID)
	if err != nil {
		return IdleAttemptOther, err
	}
	task, ok := run.Tasks[taskID]
	switch {
	case !ok || task.NativeTurn != nil:
		return IdleAttemptOther, nil
	case task.State == TaskCompletedPendingVerify && task.ResultCommit != "":
		return IdleAttemptCompleted, nil
	case run.State.IsTerminal():
		return IdleAttemptOther, nil
	case task.Attempts != 0 || task.State != TaskPending && task.State != TaskReady && task.State != TaskNeedsApproval:
		return IdleAttemptOther, nil
	case run.StoppedByOperator:
		return IdleAttemptCutOff, nil
	case run.ParentRunID != "" && (run.State == RunRunning || run.State == RunCancelling):
		return IdleAttemptCrashed, nil
	case run.State == RunRunning && run.SelectedTask == taskID && task.State != TaskNeedsApproval && task.ApprovalID == "":
		// A pause and an orderly end leave the run paused. An approval sets it
		// running before anything starts, so an approved task is not told apart.
		return IdleAttemptReadyCrashed, nil
	}
	return IdleAttemptReady, nil
}

// IsExecuting reports whether an executor currently owns the run.
func (e *Engine) IsExecuting(runID string) bool {
	e.operationMu.Lock()
	defer e.operationMu.Unlock()
	_, running := e.activeRuns[runID]
	return running || e.taskLanesExecuting(runID)
}

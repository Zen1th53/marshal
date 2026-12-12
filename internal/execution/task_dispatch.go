package execution

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"time"
)

type goalDispatchBarrier interface {
	BeginGoalDispatch(context.Context, string, string, int64) (func(), error)
}

// dispatchTask runs one task through its harness. The launch admission holds
// the goal's dispatch barrier, so a goal cancel cannot slip between the check
// and the provider start.
func (e *Engine) dispatchTask(ctx context.Context, run ExecutionRun, t TaskExecution, pkg ConstraintPackage, path string, h WorkerHarness) (TaskResult, error) {
	if err := e.ValidateRunGoal(ctx, run); err != nil {
		return TaskResult{}, err
	}
	// Preparation may read/write SQLite. Acquire operationMu only at the
	// backend launch boundary, always before opening the dispatch transaction.
	turnCtx, cancel := context.WithCancel(ctx)
	defer cancel()
	e.operationMu.Lock()
	if e.turnCancels == nil {
		e.turnCancels = map[string]context.CancelFunc{}
	}
	e.turnCancels[run.RunID] = cancel
	e.operationMu.Unlock()
	turnCtx = WithWorkerLaunchAdmission(turnCtx, func(launchCtx context.Context) (func(), error) {
		e.operationMu.Lock()
		latest, err := e.store.GetRun(launchCtx, run.RunID)
		if err != nil || latest.State != RunRunning {
			e.operationMu.Unlock()
			if err != nil {
				return nil, err
			}
			return nil, fmt.Errorf("%w: run stopped before dispatch", ErrRunBlocked)
		}
		release := func() {}
		if barrier, ok := e.goalReader.(goalDispatchBarrier); ok && run.GoalID != "" {
			release, err = barrier.BeginGoalDispatch(launchCtx, run.SessionID, run.GoalID, run.GoalRevision)
			if err != nil {
				e.operationMu.Unlock()
				return nil, err
			}
		}
		var once sync.Once
		return func() { once.Do(func() { release(); e.operationMu.Unlock() }) }, nil
	})
	type response struct {
		result TaskResult
		err    error
	}
	execute := func() response {
		if deferred, ok := h.(DeferredLaunchHarness); ok && deferred.DefersWorkerLaunch() {
			result, err := h.Execute(turnCtx, t, pkg, path)
			return response{result, err}
		}
		release, err := BeginWorkerLaunch(turnCtx)
		if err != nil {
			return response{err: err}
		}
		defer release()
		result, err := h.Execute(WithWorkerLaunchAcknowledgement(turnCtx, release), t, pkg, path)
		return response{result, err}
	}
	responseValue := execute()
	e.operationMu.Lock()
	delete(e.turnCancels, run.RunID)
	e.operationMu.Unlock()
	cancel()
	return responseValue.result, responseValue.err
}

// retainCancelledTaskResult keeps evidence and admitted-call consumption while
// the lifecycle remains CANCELLED. A late successful worker cannot complete it.
func (e *Engine) retainCancelledTaskResult(run *ExecutionRun, id string, result TaskResult) error {
	task := run.Tasks[id]
	task.State = TaskCancelled
	ended := time.Now().UTC()
	task.CompletedAt = &ended
	var captureErr error
	for _, evidence := range result.EvidenceList {
		evidence.RunID = run.RunID
		recorded, err := e.oracle.RecordEvidence(evidence)
		if err != nil {
			captureErr = errors.Join(captureErr, err)
			continue
		}
		task.CollectedEvidence = append(task.CollectedEvidence, recorded.EvidenceID)
		run.Evidence = append(run.Evidence, EvidenceRef{EvidenceID: recorded.EvidenceID, TaskID: id, Type: "tool_output", Digest: recorded.OutputDigest, Status: recorded.Status, CapturedAt: recorded.CreatedAt})
	}
	for _, claim := range result.Claims {
		claim.RunID = run.RunID
		if _, err := e.oracle.RecordClaim(claim); err != nil {
			captureErr = errors.Join(captureErr, err)
		}
	}
	run.Tasks[id] = task
	run.BudgetConsumed.ModelCalls++
	if task.Attempts > 1 {
		run.BudgetConsumed.Retries++
	}
	run.BudgetConsumed.Handoffs = len(run.Handoffs)
	if result.InputTokens >= 0 && result.OutputTokens >= 0 {
		run.BudgetConsumed.InputTokens += result.InputTokens
		run.BudgetConsumed.OutputTokens += result.OutputTokens
	}
	return captureErr
}

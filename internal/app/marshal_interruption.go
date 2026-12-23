package app

import (
	"context"

	"github.com/Zen1th53/marshal/internal/events"
	"github.com/Zen1th53/marshal/internal/marshal"
	"github.com/Zen1th53/marshal/internal/model"
)

// retryInterruptedTask is the run writer's entry point for a confirmed
// interruption. Its caller must have established that the old worker stopped.
func (s *MarshalService) retryInterruptedTask(ctx context.Context, runID string, run marshal.Run, rev int64, i, attempt int, cause model.WorkerInterruption) (bool, error) {
	if !interruptedAttemptSettled(run, i, attempt, cause) {
		return false, nil
	}
	t := &run.Tasks[i]
	limit := freshRetryLimit(s.projectSettingsSnapshot(ctx, run.Settings))
	if !t.OwnerRetryCredit && t.AutomaticFreshRetries >= limit {
		return false, nil
	}

	if err := marshal.SetTaskState(t, marshal.Returned); err != nil {
		return false, err
	}
	if reworkInTaskLane(run, *t) {
		retireInterruptedLane(t)
	} else {
		t.EvidenceAttemptBase++
	}
	t.InterruptedRetry = cause
	t.CutOffStarts = 0 // its worker ran
	t.LaunchKey = ""
	reviewUnlessPaused(&run)
	event, err := s.decisionEvent(runID, t.PlanTaskID, events.EventTypeMarshalTaskReturned, map[string]any{
		"interruption": cause.Code(), "interrupted_attempt": attempt,
		"retry": true, "fresh_session": true, "counted": false,
		"summary": redactWorkerDiagnostic(cause.Error()),
	})
	if err != nil {
		return false, err
	}
	if err := s.saveWithDecision(ctx, runID, run, rev, &event); err != nil {
		return false, err
	}
	return true, nil
}

// interruptedAttemptSettled reports whether attempt of task i was interrupted
// and nothing else decides what comes next: no pause, stop, unfinished step or
// worker that may still run.
func interruptedAttemptSettled(run marshal.Run, i, attempt int, cause model.WorkerInterruption) bool {
	t := run.Tasks[i]
	if cause.Code() == "" || t.State != marshal.Dispatched || slotAttempt(t) != attempt ||
		run.Pause != nil || run.CommandFence != "" || run.Operation != nil ||
		t.StaleProcessExitUnverified || t.QuarantinedRef != "" {
		return false
	}
	j := run.SlotIndex(t.LaunchKey)
	return j < 0 || !run.Slots[j].Active()
}

// pauseInterruptedAtLimit asks the owner for one more fresh attempt when an
// Auto task has used its automatic ones. It returns nil when that is not why
// the task was not started again.
func (s *MarshalService) pauseInterruptedAtLimit(ctx context.Context, runID string, run marshal.Run, rev int64, i, attempt int, cause model.WorkerInterruption) error {
	if run.Settings.EffectiveWorkMode() == marshal.WorkModeManual || !interruptedAttemptSettled(run, i, attempt, cause) {
		return nil
	}
	return s.checkFreshRetry(ctx, runID, run, rev, i)
}

// AllowOwnerRestart records, before a worker is ended, that the owner ordered
// its task a fresh attempt: such a restart uses up no automatic one and is not
// refused when those are used up. undo takes the order back if the worker could
// not be ended. The governed edition keeps its fixed number of attempts, as
// RetryTask does.
func (s *MarshalService) AllowOwnerRestart(ctx context.Context, runID, taskID, taskDigest string) (undo func() error, err error) {
	undo = func() error { return nil }
	if !isExtremeBuild {
		return undo, nil
	}
	if err := s.requireSafetyOwner(ctx); err != nil {
		return undo, err
	}
	changed, err := s.setOwnerRestart(ctx, runID, taskID, taskDigest, true)
	if err != nil || !changed {
		return undo, err
	}
	return func() error {
		_, err := s.setOwnerRestart(context.WithoutCancel(ctx), runID, taskID, "", false)
		return err
	}, nil
}

// setOwnerRestart changes the order on a task whose worker runs. An empty
// digest takes the task as it is.
func (s *MarshalService) setOwnerRestart(ctx context.Context, runID, taskID, taskDigest string, allowed bool) (changed bool, err error) {
	writer := s.runWriter(runID)
	writer.mu.Lock()
	defer writer.mu.Unlock()
	run, rev, err := s.load(ctx, runID)
	if err != nil {
		return false, err
	}
	i := taskIndex(run, taskID)
	if i < 0 {
		return false, model.ErrNotFound
	}
	if taskDigest != "" && TaskCommandDigest(run.Tasks[i]) != taskDigest {
		return false, model.ErrConflict
	}
	if run.Tasks[i].State != marshal.Dispatched || run.Tasks[i].OwnerRetryCredit == allowed {
		return false, nil
	}
	run.Tasks[i].OwnerRetryCredit = allowed
	return true, s.save(ctx, runID, run, rev)
}

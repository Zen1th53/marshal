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
	t := &run.Tasks[i]
	if cause.Code() == "" || t.State != marshal.Dispatched || slotAttempt(*t) != attempt ||
		run.Pause != nil || run.CommandFence != "" || run.Operation != nil ||
		t.StaleProcessExitUnverified || t.QuarantinedRef != "" {
		return false, nil
	}
	if j := run.SlotIndex(t.LaunchKey); j >= 0 && run.Slots[j].Active() {
		return false, nil
	}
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

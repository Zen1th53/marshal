package app

import (
	"context"
	"errors"

	"github.com/Zen1th53/marshal/internal/auth"
	"github.com/Zen1th53/marshal/internal/events"
	"github.com/Zen1th53/marshal/internal/marshal"
	"github.com/Zen1th53/marshal/internal/model"
)

var errSafetyProviderLimit = errors.New("no eligible provider has capacity")

var errRepositoryVerificationTimeout = errors.New("repository verification reached its time limit")

func safetyPause(code, task, detail string, resume marshal.RunState) marshal.Pause {
	return marshal.Pause{
		Code: code, Kind: marshal.SafetyDecisionKind, TaskID: task, Detail: detail,
		Reason:      marshal.SafetyPauseReason(code),
		Resolutions: []string{"Continue or stop the run."},
		ResumeState: resume, Action: marshal.PauseResume,
	}
}

func (s *MarshalService) checkFreshRetry(ctx context.Context, runID string, run marshal.Run, rev int64, i int) error {
	t := run.Tasks[i]
	if t.OwnerRetryCredit || t.AutomaticFreshRetries < freshRetryLimit(s.projectSettingsSnapshot(ctx, run.Settings)) {
		return nil
	}
	pause := safetyPause(marshal.CodeRetriesUsed, t.PlanTaskID, "", run.State)
	if s.providerRetryPending(ctx, runID, t.PlanTaskID) {
		pause.Reason = pause.ProviderRetryReason()
	}
	pauseMarshal(&run, pause)
	if err := s.save(ctx, runID, run, rev); err != nil {
		return err
	}
	return marshalPauseError(run)
}

// A provider cooldown clears its streak. Use the latest return so an older
// outage cannot be mistaken for a subsequent review refusal.
func (s *MarshalService) providerRetryPending(ctx context.Context, runID, taskID string) bool {
	history, err := s.Store.MarshalDecisions(ctx, runID)
	if err != nil {
		return false
	}
	for i := len(history) - 1; i >= 0; i-- {
		e := history[i]
		if e.TaskID != taskID {
			continue
		}
		switch e.Type {
		case events.EventTypeMarshalTaskReturned:
			kind, _ := e.Data["infra_failure"].(string)
			return kind != "" && infraKindCoolsProvider(kind)
		case events.EventTypeMarshalTaskDispatched:
			return false
		}
	}
	return false
}

func recordFreshRetry(t *marshal.Task) {
	if t.OwnerRetryCredit {
		t.OwnerRetryCredit = false
	} else {
		t.AutomaticFreshRetries++
	}
}

func (s *MarshalService) requireSafetyOwner(ctx context.Context) error {
	owner, ok := auth.LocalFromContext(ctx)
	if s.runtime == nil || !ok || ctx.Value(localControlKey{}) != s.runtime || owner.ProjectID() != s.runtime.ProjectIdentity() {
		return model.ErrUnauthorized
	}
	return nil
}

// StopAtSafetyDecision records the owner's stop and leaves any admitted
// worker attached to its collector. A later explicit resume can continue.
func (s *MarshalService) StopAtSafetyDecision(ctx context.Context, runID, noticeID string) error {
	if err := s.requireSafetyOwner(ctx); err != nil {
		return err
	}
	writer := s.runWriter(runID)
	writer.mu.Lock()
	defer writer.mu.Unlock()
	run, rev, err := s.load(ctx, runID)
	if err != nil {
		return err
	}
	if !run.Pause.SafetyDecision() || run.Pause.Kind != marshal.SafetyDecisionKind || noticeID == "" || run.Pause.NoticeID != noticeID {
		return model.ErrConflict
	}
	run.Pause.Kind = marshal.SafetyStoppedKind
	return s.save(ctx, runID, run, rev)
}

// applySafetyContinuation records the owner's decision on a safety pause. Only
// the automatic-retry bound keeps a decision (one extra owner retry); a pause
// saved by an older version for a budget or wall-time limit just continues.
func applySafetyContinuation(run *marshal.Run) {
	p := run.Pause
	if !p.SafetyDecision() {
		return
	}
	switch p.Code {
	case marshal.CodeRetriesUsed:
		if i := taskIndex(*run, p.TaskID); i >= 0 {
			run.Tasks[i].OwnerRetryCredit = true
		}
	}
}

// A worker can report another cause while a safety card is already open.
// Keep the current decision bound to its notice and show later causes in
// order, once the owner has acted.
func deferPauseDuringSafetyDecision(run *marshal.Run, next marshal.Pause) bool {
	if run.State != marshal.AwaitingUser || !run.Pause.SafetyDecision() {
		return false
	}
	if run.Pause.Code == next.Code && run.Pause.TaskID == next.TaskID {
		return true
	}
	for _, p := range run.DeferredSafetyPauses {
		if p.Code == next.Code && p.TaskID == next.TaskID {
			return true
		}
	}
	run.DeferredSafetyPauses = append(run.DeferredSafetyPauses, next)
	return true
}

func continueSafetyRun(run *marshal.Run) {
	applySafetyContinuation(run)
	run.State, run.Pause = run.Pause.ResumeState, nil
	if len(run.DeferredSafetyPauses) == 0 {
		return
	}
	next := run.DeferredSafetyPauses[0]
	run.DeferredSafetyPauses = run.DeferredSafetyPauses[1:]
	if next.ResumeState == marshal.AwaitingUser {
		next.ResumeState = run.State
	}
	run.State, run.Pause = marshal.AwaitingUser, &next
}

// verificationScope bounds the complete repository verification, including
// checker failovers. It is separate from the worker launch context.
func (s *MarshalService) verificationScope(ctx context.Context, run marshal.Run) (context.Context, context.CancelFunc) {
	if isExtremeBuild {
		if limit := effectiveVerificationTimeout(s.projectSettingsSnapshot(ctx, run.Settings)); limit > 0 {
			return context.WithTimeoutCause(ctx, limit, errRepositoryVerificationTimeout)
		}
	}
	return ctx, func() {}
}

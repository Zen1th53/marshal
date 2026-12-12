package app

import (
	"context"
	"errors"
	"time"

	"github.com/Zen1th53/marshal/internal/auth"
	"github.com/Zen1th53/marshal/internal/marshal"
	"github.com/Zen1th53/marshal/internal/model"
	"github.com/Zen1th53/marshal/internal/plan"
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

func (s *MarshalService) goalWallRemaining(ctx context.Context, run marshal.Run) (time.Duration, bool) {
	if run.GoalWallStarted.IsZero() || run.GoalWallContinued || !goalWallActive(run.State) {
		return 0, false
	}
	limit := goalWallTime(s.projectSettingsSnapshot(ctx, run.Settings))
	if limit == 0 {
		return 0, false
	}
	return limit - s.clock().Sub(run.GoalWallStarted), true
}

func goalWallActive(state marshal.RunState) bool {
	switch state {
	case marshal.Approved, marshal.Dispatching, marshal.Reviewing, marshal.Merging, marshal.Verifying:
		return true
	}
	return false
}

// checkGoalWallTime is called with the run writer held. It never changes the
// operation, the worker slots or the contexts used to collect their results.
func (s *MarshalService) checkGoalWallTime(ctx context.Context, runID string) (bool, error) {
	if !isExtremeBuild {
		return false, nil
	}
	run, rev, err := s.load(ctx, runID)
	if err != nil {
		return false, err
	}
	if run.GoalWallStarted.IsZero() && goalWallActive(run.State) {
		if err := s.startGoalWallTime(ctx, &run); err != nil {
			return false, err
		}
		if err := s.save(ctx, runID, run, rev); err != nil {
			return false, err
		}
		rev++
	}
	if remaining, armed := s.goalWallRemaining(ctx, run); armed && remaining <= 0 {
		pauseMarshal(&run, safetyPause(marshal.CodeWallTime, "", "", run.State))
		return true, s.save(ctx, runID, run, rev)
	}
	return false, nil
}

// An admitted replacement plan or Manual order for the same canonical goal
// inherits the goal clock and any decision already made on it.
func (s *MarshalService) startGoalWallTime(ctx context.Context, run *marshal.Run) error {
	run.GoalWallStarted = s.clock()
	p, err := s.Store.GetPlan(ctx, run.PlanID, run.PlanVersion)
	if errors.Is(err, plan.ErrPlanNotFound) {
		return nil
	}
	if err != nil {
		return err
	}
	run.GoalWallID = p.Goal.GoalID
	if run.GoalWallID == "" {
		return nil
	}
	runs, err := s.Store.MarshalRuns(ctx, s.ProjectID)
	if err != nil {
		return err
	}
	for _, record := range runs {
		previous := record.Value
		if previous.GoalWallID != run.GoalWallID || previous.GoalWallStarted.IsZero() {
			continue
		}
		if previous.GoalWallStarted.Before(run.GoalWallStarted) {
			run.GoalWallStarted = previous.GoalWallStarted
		}
		run.GoalWallContinued = run.GoalWallContinued || previous.GoalWallContinued
	}
	return nil
}

func (s *MarshalService) goalWallTimer(ctx context.Context, runID string) (*time.Timer, <-chan time.Time) {
	if isExtremeBuild {
		if run, _, err := s.load(ctx, runID); err == nil && !run.GoalWallStarted.IsZero() &&
			!run.GoalWallContinued && goalWallActive(run.State) {
			delay := time.Minute
			if remaining, armed := s.goalWallRemaining(ctx, run); armed {
				delay = min(remaining, delay)
			}
			timer := time.NewTimer(delay)
			return timer, timer.C
		}
	}
	return nil, nil
}

func (s *MarshalService) checkFreshRetry(ctx context.Context, runID string, run marshal.Run, rev int64, i int) error {
	t := run.Tasks[i]
	if t.OwnerRetryCredit || t.AutomaticFreshRetries < freshRetryLimit(s.projectSettingsSnapshot(ctx, run.Settings)) {
		return nil
	}
	pauseMarshal(&run, safetyPause(marshal.CodeRetriesUsed, t.PlanTaskID, "", run.State))
	if err := s.save(ctx, runID, run, rev); err != nil {
		return err
	}
	return marshalPauseError(run)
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

func applySafetyContinuation(run *marshal.Run) {
	p := run.Pause
	if !p.SafetyDecision() {
		return
	}
	switch p.Code {
	case marshal.CodeWallTime:
		run.GoalWallContinued = true
	case marshal.CodeBudget:
		if !run.ManualTaskWallPaused() {
			run.BudgetContinued = true
		}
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

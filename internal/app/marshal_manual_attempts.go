package app

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/Zen1th53/marshal/internal/marshal"
	"github.com/Zen1th53/marshal/internal/marshal/driver"
	"github.com/Zen1th53/marshal/internal/model"
	"github.com/Zen1th53/marshal/internal/worktree"
)

var errManualAttemptStopped = errors.New("stopped by owner")

// IsManualAttemptStopped identifies the owner's cancellation cause or the
// result of a cleanly settled stop. A stop with a settlement error is an error.
func IsManualAttemptStopped(err error) bool { return err == errManualAttemptStopped }

type manualAttemptRequestKey struct{}
type activeManualAttemptKey struct{}
type manualAttemptObserverKey struct{}
type manualBuildWallKey struct{}

// manualBuildWall tracks preparation and worker time under the run writer's lock.
type manualBuildWall struct {
	started, ended time.Time
	exhausted      string
	recorded       bool
}

func manualBuildWallOf(ctx context.Context) *manualBuildWall {
	wall, _ := ctx.Value(manualBuildWallKey{}).(*manualBuildWall)
	return wall
}

func (w *manualBuildWall) elapsed() time.Duration {
	end := w.ended
	if end.IsZero() {
		end = time.Now()
	}
	return max(0, end.Sub(w.started))
}

func WithManualAttemptRequest(ctx context.Context, id string) context.Context {
	return context.WithValue(ctx, manualAttemptRequestKey{}, id)
}

func WithManualAttemptObserver(ctx context.Context, notify func()) context.Context {
	return context.WithValue(ctx, manualAttemptObserverKey{}, notify)
}

type liveManualAttempt struct {
	runID  string
	ctx    context.Context
	cancel context.CancelCauseFunc
}

type manualAttemptRegistry struct {
	mu   sync.Mutex
	live map[string]liveManualAttempt
}

func (r *Runtime) startManualAttempt(ctx context.Context, runID, task, stage string, deadline time.Time) (context.Context, marshal.ManualAttempt, func() error, error) {
	id, _ := ctx.Value(manualAttemptRequestKey{}).(string)
	if id == "" {
		var err error
		id, err = model.NewID("manual-attempt-")
		if err != nil {
			return nil, marshal.ManualAttempt{}, nil, err
		}
	}
	now := time.Now().UTC()
	phase := map[string]string{
		"build": "starting worker", "review": "reviewing hand-in", "merge": "integrating hand-in",
		"check": "checking integration", "close": "delivering run",
	}[stage]
	a := marshal.ManualAttempt{RequestID: id, RunID: runID, TaskID: task, Stage: stage, Phase: phase, Started: now, Deadline: deadline.UTC()}
	if deadline, ok := ctx.Deadline(); ok && deadline.Before(a.Deadline) {
		a.Deadline = deadline.UTC()
	}
	// The owner's stop cancels stopCtx, which has no deadline of its own:
	// it still reaches follow-up work detached from the attempt's deadline
	// (driver.DetachDeadline) after that deadline has passed.
	stopCtx, cancel := context.WithCancelCause(ctx)
	attemptCtx, release := context.WithDeadline(driver.WithStopAnchor(stopCtx), a.Deadline)
	reg := &r.manualAttempts
	reg.mu.Lock()
	err := r.store.StartManualAttempt(ctx, r.ProjectID(), a)
	if err == nil {
		if reg.live == nil {
			reg.live = make(map[string]liveManualAttempt)
		}
		reg.live[id] = liveManualAttempt{runID, stopCtx, cancel}
	}
	reg.mu.Unlock()
	if err != nil {
		cancel(nil)
		release()
		return nil, marshal.ManualAttempt{}, nil, err
	}
	if notify, _ := ctx.Value(manualAttemptObserverKey{}).(func()); notify != nil {
		notify()
	}
	kept := new(atomic.Bool)
	attemptCtx = context.WithValue(attemptCtx, manualHandInKeptKey{}, kept)
	return context.WithValue(attemptCtx, activeManualAttemptKey{}, id), a, func() error {
		reg.mu.Lock()
		delete(reg.live, id)
		cause := context.Cause(stopCtx)
		if cause == nil {
			cause = context.Cause(attemptCtx)
		}
		if kept.Load() && errors.Is(cause, context.DeadlineExceeded) {
			// The worker's hand-in was recorded before the time ran out.
			cause = nil
		}
		reg.mu.Unlock()
		cancel(nil)
		release()
		return cause
	}, nil
}

func (reg *manualAttemptRegistry) requestForRun(runID string) string {
	reg.mu.Lock()
	defer reg.mu.Unlock()
	for request, a := range reg.live {
		if a.runID == runID {
			return request
		}
	}
	return ""
}

// StopManualAttempt cancels only the request named by the Board.
func (r *Runtime) StopManualAttempt(ctx context.Context, runID, request string) (bool, error) {
	if err := r.requireLifecycleOwner(); err != nil {
		return false, err
	}
	if err := ctx.Err(); err != nil {
		return false, err
	}
	reg := &r.manualAttempts
	reg.mu.Lock()
	defer reg.mu.Unlock()
	if a, ok := reg.live[request]; ok && a.runID == runID && a.ctx.Err() == nil {
		a.cancel(errManualAttemptStopped)
		return true, nil
	}
	return false, nil
}

func (r *Runtime) finishManualAttempt(ctx context.Context, s *MarshalService, a marshal.ManualAttempt, cause, stageErr error, outcome string) error {
	switch {
	case errors.Is(cause, errManualAttemptStopped):
		outcome = cause.Error()
	case errors.Is(cause, context.DeadlineExceeded) || errors.Is(stageErr, ErrMarshalTurnTimeout) || errors.Is(stageErr, context.DeadlineExceeded):
		outcome = "timed out"
	case cause != nil:
		outcome = "interrupted"
	case stageErr != nil:
		outcome = "failed"
	case outcome == "":
		outcome = "completed"
	}
	ctx = context.WithoutCancel(ctx)
	interrupted := outcome == "stopped by owner" || outcome == "timed out" || outcome == "interrupted"
	var chargeErr, recoveryErr error
	if wall := manualBuildWallOf(ctx); wall != nil && !wall.started.IsZero() && !wall.recorded {
		phase, charge := "dispatch_wall", zeroMarshalCharge()
		if interrupted {
			phase, charge = "dispatch_interrupted", marshal.Charge{}
		}
		charge.WallTime = wall.elapsed()
		chargeErr = s.recordMarshalCharge(ctx, a.RunID, a.TaskID, phase, charge)
	}
	if interrupted {
		recoveryErr = s.recoverManualAttempt(ctx, a)
	}
	saveErr := r.store.FinishManualAttempt(ctx, r.ProjectID(), a.RequestID, outcome, time.Now())
	if IsManualAttemptStopped(cause) && chargeErr == nil && recoveryErr == nil && saveErr == nil && onlyManualCancellation(stageErr) {
		return errManualAttemptStopped
	}
	if cause != nil {
		stageErr = fmt.Errorf("Manual %s %s: %w", a.Stage, outcome, errors.Join(cause, stageErr))
	} else if a.Stage == "build" && outcome == "timed out" {
		stageErr = fmt.Errorf("Manual build timed out: %w", stageErr)
	}
	if chargeErr != nil || recoveryErr != nil || saveErr != nil {
		return errors.Join(stageErr, chargeErr, recoveryErr, saveErr)
	}
	return stageErr
}

func onlyManualCancellation(err error) bool {
	switch e := err.(type) {
	case interface{ Unwrap() []error }:
		for _, child := range e.Unwrap() {
			if !onlyManualCancellation(child) {
				return false
			}
		}
		return true
	case interface{ Unwrap() error }:
		return onlyManualCancellation(e.Unwrap())
	default:
		return err == nil || err == context.Canceled || IsManualAttemptStopped(err)
	}
}

// recoverManualAttempt follows the lifecycle journal before changing any
// task state. A published commit or recorded hand-in wins over a retry.
func (s *MarshalService) recoverManualAttempt(ctx context.Context, a marshal.ManualAttempt) error {
	return s.settleManualAttempt(ctx, a, false)
}

func (s *MarshalService) settleManualAttempt(ctx context.Context, a marshal.ManualAttempt, restart bool) error {
	run, rev, err := s.load(ctx, a.RunID)
	if err != nil {
		return err
	}
	workerGone := false
	keep := func(path string) error {
		if path == "" {
			return nil
		}
		note := "interrupted work kept at " + path
		if strings.Contains(a.Phase, note) {
			return nil
		}
		a.Phase += " · " + note
		return s.Store.SetManualAttemptPhase(ctx, s.ProjectID, a.RequestID, a.Phase)
	}
	if op := run.Operation; op != nil && (op.TaskID == a.TaskID || a.Stage == "merge" && op.TaskID == "") {
		if request, _ := op.Event.Data["manual_request_id"].(string); request != "" && request != a.RequestID {
			return nil
		}
		if a.Stage == "build" && op.Kind == "hand-in" && op.HandIn == nil {
			// No hand-in was staged. Keep the checkout instead of treating
			// its HEAD as a result in ordinary lifecycle recovery.
			if err := s.abandonOperationBecause(ctx, a.RunID, op, "Manual build interrupted before hand-in"); err != nil {
				return err
			}
			run, rev, err = s.load(ctx, a.RunID)
		} else {
			workerGone = op.Kind == "launch" && op.LaunchBase != nil && !op.LaunchBase.ProcessStarted
			run, rev, err = s.recoverOperation(context.WithValue(ctx, activeManualAttemptKey{}, a.RequestID), a.RunID, run, rev)
		}
		if err != nil {
			return err
		}
	}
	if a.Stage != "build" || run.Operation != nil {
		return nil
	}
	i := taskIndex(run, a.TaskID)
	if i < 0 {
		return nil
	}
	t := &run.Tasks[i]
	if t.State != marshal.Dispatched {
		if restart && t.State == marshal.Queued && t.LaunchKey == "" && t.ResultCommit == "" && t.FailedAttemptCommit == "" {
			// A launch may have stopped after checkout preparation but
			// before dispatch was published.
			path, err := s.retireInterruptedTaskCheckout(ctx, a.RunID, *t, workerGone)
			if err != nil || path == "" {
				return err
			}
			if err := keep(path); err != nil {
				return err
			}
			t.Branch = marshalTaskBranch(a.RunID, a.TaskID, rev+1)
			return s.save(ctx, a.RunID, run, rev)
		}
		return nil
	}
	if t.LaunchKey != "" {
		if s.LaunchSupervisor == nil {
			return nil
		}
		disp, err := s.LaunchSupervisor.Inspect(t.LaunchKey)
		if err != nil {
			return err
		}
		if disp != driver.LaunchExited && disp != driver.LaunchAbsent {
			// Existing launch recovery owns ambiguous or live workers.
			return nil
		}
		workerGone = disp == driver.LaunchExited
		run, rev, err = s.reconcileWorkerSlots(ctx, a.RunID, run, rev, false)
		if err != nil {
			return err
		}
		t = &run.Tasks[i]
	}
	if !marshal.ManualSafeguardsOptional && t.Mode == marshal.Governed && s.runtime != nil {
		parts, err := s.runtime.process05Runs(ctx, run)
		if err != nil {
			return err
		}
		if len(parts) > 0 {
			if err := s.runtime.Execution().Engine().SettleInterruptedManualTask(ctx, parts[0].RunID, a.TaskID, a.RequestID, restart, keep); err != nil {
				return err
			}
		}
	}
	if restart {
		path, err := s.retireInterruptedTaskCheckout(ctx, a.RunID, *t, workerGone)
		if err != nil {
			return err
		}
		if err := keep(path); err != nil {
			return err
		}
	}
	// A new explicit build gets its own branch and evidence attempt.
	if err := marshal.SetTaskState(t, marshal.Queued); err != nil {
		return err
	}
	t.Branch = marshalTaskBranch(a.RunID, a.TaskID, rev+1)
	t.ResultCommit, t.FailedAttemptCommit, t.LaunchKey = "", "", ""
	t.EvidenceAttemptBase++
	return s.save(ctx, a.RunID, run, rev)
}

func (s *MarshalService) retireInterruptedTaskCheckout(ctx context.Context, runID string, task marshal.Task, workerGone bool) (string, error) {
	if task.Branch == "" || task.BaseCommit == "" {
		return "", nil
	}
	if err := validateMarshalTaskIdentity(runID, task); err != nil {
		return "", err
	}
	wm := worktree.New(s.Repository, s.Worktrees)
	return wm.RetireInterrupted(ctx, model.WorktreeRequest{
		TaskID: taskArtifactID(runID, task), Branch: task.Branch, BaseCommit: task.BaseCommit,
	}, workerGone)
}

func (s *MarshalService) recoverManualAttempts(ctx context.Context) error {
	attempts, err := s.Store.ManualAttempts(ctx, s.ProjectID, "")
	if err != nil {
		return err
	}
	for _, a := range attempts {
		if err := s.settleManualAttempt(ctx, a, true); err != nil {
			// A retained intent still needs the normal lifecycle recovery
			// path, which records the problem on the run.
			run, _, readErr := s.load(ctx, a.RunID)
			if readErr != nil || run.Operation == nil {
				return errors.Join(err, readErr)
			}
		}
		if err := s.Store.FinishManualAttempt(ctx, s.ProjectID, a.RequestID, s.settledManualOutcome(ctx, a), time.Now()); err != nil {
			return err
		}
	}
	return nil
}

// settledManualOutcome is the outcome to record for an attempt whose owner
// process is gone, after its effects were reconciled. A build whose hand-in
// was recorded before the process died, or a review whose verdict was stored,
// finished: calling it interrupted would leave the Board showing a step that
// ended as one still waiting. Anything else was interrupted.
func (s *MarshalService) settledManualOutcome(ctx context.Context, a marshal.ManualAttempt) string {
	run, err := s.Snapshot(ctx, a.RunID)
	if err != nil {
		return "interrupted"
	}
	i := taskIndex(run, a.TaskID)
	if i < 0 {
		return "interrupted"
	}
	t := run.Tasks[i]
	switch a.Stage {
	case "build":
		switch t.State {
		case marshal.HandedIn, marshal.Accepted, marshal.Merged:
			if t.ResultCommit != "" {
				return "completed"
			}
		}
	case "review":
		if review, err := s.Store.GetMarshalReview(ctx, a.RunID, a.TaskID, MarshalReviewAttempt(t)); err == nil {
			if outcome := ManualReviewOutcome(review.Value.Verdict, t.State); outcome != "" {
				return outcome
			}
		}
	}
	return "interrupted"
}

func manualAttemptStage(stage string) string {
	switch strings.TrimSuffix(stage, ".skip-tests") {
	case "build":
		return "build"
	case "review", "merge", "check", "close":
		return stage
	default:
		return ""
	}
}

type manualHandInKeptKey struct{}

// markManualHandInKept records that the attempt's hand-in is saved, so a
// deadline passing afterwards does not count the attempt as timed out.
func markManualHandInKept(ctx context.Context) {
	if kept, _ := ctx.Value(manualHandInKeptKey{}).(*atomic.Bool); kept != nil {
		kept.Store(true)
	}
}

package app

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/Zen1th53/marshal/internal/marshal"
	"github.com/Zen1th53/marshal/internal/marshal/driver"
	"github.com/Zen1th53/marshal/internal/model"
	"github.com/Zen1th53/marshal/internal/store"
	"github.com/Zen1th53/marshal/internal/workerlog"
	"github.com/Zen1th53/marshal/internal/worktree"
)

var errManualAttemptStopped = errors.New(marshal.ManualStopped)

// IsManualAttemptStopped identifies the owner's cancellation cause or the
// result of a cleanly settled stop. A stop with a settlement error is an error.
func IsManualAttemptStopped(err error) bool { return err == errManualAttemptStopped }

// ManualAttemptStopCause is the cause to cancel a Manual step's context with
// when the owner stops it before its attempt is recorded (a build still
// starting): the step then ends as stopped by owner.
func ManualAttemptStopCause() error { return errManualAttemptStopped }

type manualAttemptRequestKey struct{}
type activeManualAttemptKey struct{}
type manualAttemptObserverKey struct{}
type manualBuildWallKey struct{}

// manualBuildWall tracks preparation and worker time under the run writer's lock.
type manualBuildWall struct {
	started, ended time.Time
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

type manualStoppedKey struct{}

// WithStopCheck gives a Manual step that nobody ordered just now a last look at
// the owner's Stop. A Stop finds a step by its attempt, so the step asks once
// its attempt is recorded: one of the two always sees the other.
func WithStopCheck(ctx context.Context, stopped func() bool) context.Context {
	return context.WithValue(ctx, manualStoppedKey{}, stopped)
}

// StartsByItself reports a step with such a look. It is never saved as an order
// of the owner, which would outlive the Stop.
func StartsByItself(ctx context.Context) bool {
	return ctx.Value(manualStoppedKey{}) != nil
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
		"build": marshal.ManualStarting, "review": "reviewing hand-in", "merge": "integrating hand-in",
		"check": "checking integration", "close": "delivering run",
	}[stage]
	a := marshal.ManualAttempt{RequestID: id, RunID: runID, TaskID: task, Stage: stage, Phase: phase, Started: now, Deadline: deadline.UTC()}
	if !a.Deadline.IsZero() {
		if deadline, ok := ctx.Deadline(); ok && deadline.Before(a.Deadline) {
			a.Deadline = deadline.UTC()
		}
	} else if stage == "review" {
		a.Phase = marshal.ManualReviewQueued
	}
	// The owner's stop cancels stopCtx, which has no deadline of its own:
	// it still reaches follow-up work detached from the attempt's deadline
	// (driver.DetachDeadline) after that deadline has passed.
	stopCtx, cancel := context.WithCancelCause(ctx)
	attemptCtx := driver.WithStopAnchor(stopCtx)
	release := func() {}
	if !a.Deadline.IsZero() {
		attemptCtx, release = context.WithDeadline(attemptCtx, a.Deadline)
	}
	reg := &r.manualAttempts
	reg.mu.Lock()
	err := r.store.StartManualAttempt(ctx, r.ProjectID(), a)
	prefix := "manual-attempt-"
	if stage == "build" && IsOwnerSequenceTask(ctx) {
		// A capacity retry keeps the order's request family so restart
		// can recognize the later attempt which actually launched.
		prefix = a.RequestID + "-"
	}
	for errors.Is(err, store.ErrManualAttemptExists) {
		// The same command context can be used again after a run revision
		// conflict. Keep its previous attempt and give this attempt its own ID.
		id, err = model.NewID(prefix)
		if err == nil {
			a.RequestID = id
			err = r.store.StartManualAttempt(ctx, r.ProjectID(), a)
		}
	}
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
		if ctx.Err() != nil {
			return nil, marshal.ManualAttempt{}, nil, ctx.Err()
		}
		return nil, marshal.ManualAttempt{}, nil, errors.New("Marshal could not record the start of this Manual step. Try the command again.")
	}
	if notify, _ := ctx.Value(manualAttemptObserverKey{}).(func()); notify != nil {
		notify()
	}
	if stopped, _ := ctx.Value(manualStoppedKey{}).(func() bool); stopped != nil && stopped() {
		cancel(errManualAttemptStopped)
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

// ManualAttemptRunning reports whether this runtime still owns the saved attempt.
func (r *Runtime) ManualAttemptRunning(runID, request string) bool {
	if r == nil {
		return false
	}
	reg := &r.manualAttempts
	reg.mu.Lock()
	defer reg.mu.Unlock()
	a, ok := reg.live[request]
	return ok && a.runID == runID && a.ctx.Err() == nil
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
	a, ok := reg.live[request]
	ok = ok && a.runID == runID && a.ctx.Err() == nil
	if ok {
		a.cancel(errManualAttemptStopped)
	}
	reg.mu.Unlock()
	if ok {
		// Settling takes a moment. A crash meanwhile must not turn the owner's
		// stop into an interruption; without this note only that is lost.
		_ = r.store.SetManualAttemptOutcome(context.WithoutCancel(ctx), r.ProjectID(), request, marshal.ManualStopped)
	}
	return ok, nil
}

func (r *Runtime) finishManualAttempt(ctx context.Context, s *MarshalService, a marshal.ManualAttempt, cause, stageErr error, outcome string) error {
	switch {
	case errors.Is(cause, errManualAttemptStopped):
		outcome = cause.Error()
	case errors.Is(cause, context.DeadlineExceeded) || errors.Is(stageErr, ErrMarshalTurnTimeout) || errors.Is(stageErr, context.DeadlineExceeded):
		outcome = marshal.ManualTimedOut
	case cause != nil:
		outcome = marshal.ManualInterrupted
	case a.Stage == "close" && strings.HasPrefix(outcome, deliveryStopped):
	case stageErr != nil && (a.Stage != "review" || outcome == ""):
		outcome = marshal.ManualFailed
	case outcome == "":
		outcome = "completed"
	}
	ctx = context.WithoutCancel(ctx)
	interrupted := outcome == marshal.ManualStopped || outcome == marshal.ManualTimedOut || outcome == marshal.ManualInterrupted
	var chargeErr, recoveryErr error
	if wall := manualBuildWallOf(ctx); wall != nil && !wall.started.IsZero() && !wall.recorded {
		phase, charge := "dispatch_wall", zeroMarshalCharge()
		if interrupted {
			phase, charge = "dispatch_interrupted", marshal.Charge{}
		}
		charge.WallTime = wall.elapsed()
		chargeErr = s.recordMarshalCharge(ctx, a.RunID, a.TaskID, phase, charge)
	}
	keptWork := ""
	if interrupted && (a.Stage != "review" || !a.Deadline.IsZero()) {
		if a.Stage == "build" && outcome == marshal.ManualTimedOut {
			keptWork, recoveryErr = s.settleTimedOutManualBuild(ctx, a)
		} else {
			recoveryErr = s.recoverManualAttempt(ctx, a)
		}
	} else if a.Stage == "build" && outcome == marshal.ManualFailed {
		recoveryErr = s.settleFailedManualBuild(ctx, a)
	}
	if a.Stage == "build" && outcome == marshal.ManualTimedOut {
		// One plain sentence: the limit, where the work is and how to go
		// on. The deadline's own error says nothing more.
		if marshal.ManualSafeguardsOptional && keptWork != "" {
			keptWork = s.manualWorktreeLocation(keptWork, a.TaskID)
		}
		stageErr = &ManualBuildTimeoutError{TaskID: a.TaskID, Limit: a.Deadline.Sub(a.Started).Round(time.Minute), KeptWork: keptWork, Continues: marshal.ManualSafeguardsOptional}
	}
	if a.Stage == "build" && (outcome == marshal.ManualTimedOut || outcome == marshal.ManualFailed) {
		// A Marshal that starts later says it too. Without this note only
		// that is lost.
		if reason := savedBuildEnd(stageErr); reason != "" {
			_ = r.store.SaveManualBuildEnd(ctx, r.ProjectID(), a.RunID, a.RequestID, reason)
		}
	}
	saveErr := r.store.FinishManualAttempt(ctx, r.ProjectID(), a.RequestID, outcome, time.Now())
	if saveErr != nil {
		saveErr = errors.New("Marshal could not save the outcome of this Manual step. Check the run status before retrying.")
	}
	if IsManualAttemptStopped(cause) && chargeErr == nil && recoveryErr == nil && saveErr == nil && onlyManualCancellation(stageErr) {
		return errManualAttemptStopped
	}
	if cause != nil && !(a.Stage == "build" && outcome == marshal.ManualTimedOut) {
		stageErr = fmt.Errorf("Manual %s %s: %w", a.Stage, outcome, errors.Join(cause, stageErr))
	}
	if chargeErr != nil || recoveryErr != nil || saveErr != nil {
		return errors.Join(stageErr, chargeErr, recoveryErr, saveErr)
	}
	return stageErr
}

// manualWorktreeLocation describes a checkout relative to the project when it
// is inside the project. An external checkout is identified by its task.
func (s *MarshalService) manualWorktreeLocation(worktree, taskID string) string {
	rel, err := filepath.Rel(s.Repository, worktree)
	if err != nil || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
		return "the worktree for " + taskID
	}
	return rel
}

func onlyManualCancellation(err error) bool {
	switch e := err.(type) {
	case *exec.ExitError:
		// The stop also kills the helper process that ran, such as Git.
		return e.ProcessState != nil && !e.Exited()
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

// ManualBuildTimeoutError is a Manual build stopped at its time limit.
type ManualBuildTimeoutError struct {
	TaskID   string
	Limit    time.Duration
	KeptWork string
	// Continues is true when the next build continues from KeptWork
	// (default edition); otherwise it starts afresh in a new worktree and
	// KeptWork is only left for the owner to look at.
	Continues bool
}

func (e *ManualBuildTimeoutError) Error() string {
	limit := strings.TrimSuffix(strings.TrimSuffix(e.Limit.String(), "0s"), "0m")
	raise := "raise the limit with /marshal settings manual-build-minutes <minutes>"
	if e.KeptWork == "" {
		return fmt.Sprintf("Task %s reached its build limit of %s and was stopped; build it again with /marshal build %s, and to give it more time, %s.", e.TaskID, limit, e.TaskID, raise)
	}
	if !e.Continues {
		return fmt.Sprintf("Task %s reached its build limit of %s and was stopped; its unfinished work stays in %s for you to look at, and building it again (/marshal build %s) starts afresh in a new worktree; to give it more time, %s.", e.TaskID, limit, e.KeptWork, e.TaskID, raise)
	}
	return fmt.Sprintf("Task %s reached its build limit of %s and was stopped; its unfinished work is kept in %s, and building it again (/marshal build %s) continues from that work; to give it more time, %s.", e.TaskID, limit, e.KeptWork, e.TaskID, raise)
}

// Is lets a timed-out build still read as a deadline to its callers.
func (e *ManualBuildTimeoutError) Is(target error) bool { return target == context.DeadlineExceeded }

// settleTimedOutManualBuild settles a build stopped at its time limit. In the
// default edition its unfinished work (uncommitted edits or commits) stays
// where it is and the task keeps its branch and base, so the next build
// continues there; the path is returned. Otherwise it is settled as any
// interrupted build.
func (s *MarshalService) settleTimedOutManualBuild(ctx context.Context, a marshal.ManualAttempt) (string, error) {
	if !marshal.ManualSafeguardsOptional {
		// The next build starts afresh; the worktree is still named so the
		// owner can look at what the worker left.
		path := ""
		if run, _, err := s.load(ctx, a.RunID); err == nil {
			if i := taskIndex(run, a.TaskID); i >= 0 {
				path = s.unfinishedTaskWork(ctx, a.RunID, run.Tasks[i])
			}
		}
		return path, s.settleManualAttempt(ctx, a, false)
	}
	kept := ""
	err := s.settleManualAttemptAs(ctx, a, false, true, &kept)
	return kept, err
}

func (s *MarshalService) settleManualAttempt(ctx context.Context, a marshal.ManualAttempt, restart bool) error {
	return s.settleManualAttemptAs(ctx, a, restart, false, nil)
}

// unfinishedTaskWork is the task's worktree when it holds work of an ended
// build: edits, new files or commits past the task's base.
func (s *MarshalService) unfinishedTaskWork(ctx context.Context, runID string, t marshal.Task) string {
	if t.Branch == "" || t.BaseCommit == "" || s.Worktrees == "" {
		return ""
	}
	dir := filepath.Join(s.Worktrees, taskArtifactID(runID, t))
	if info, err := os.Stat(dir); err != nil || !info.IsDir() {
		return ""
	}
	branch, err := gitMarshal(ctx, dir, "symbolic-ref", "--short", "HEAD")
	if err != nil || strings.TrimSpace(branch) != t.Branch {
		return ""
	}
	head, err := gitMarshal(ctx, dir, "rev-parse", "HEAD")
	if err != nil {
		return ""
	}
	if head != t.BaseCommit {
		if _, err := gitMarshal(ctx, s.Repository, "merge-base", "--is-ancestor", t.BaseCommit, head); err == nil {
			return dir
		}
		if merging, err := gitMarshal(ctx, dir, "rev-parse", "-q", "--verify", "MERGE_HEAD"); err == nil && merging == t.BaseCommit {
			// A carry onto the merged work stopped on a conflict.
			return dir
		}
		return ""
	}
	status, err := gitMarshalStdout(ctx, dir, "status", "--porcelain=v1", "--untracked-files=all")
	if err != nil || strings.TrimSpace(status) == "" {
		return ""
	}
	return dir
}

func (s *MarshalService) settleManualAttemptAs(ctx context.Context, a marshal.ManualAttempt, restart, keepWork bool, kept *string) error {
	run, rev, err := s.load(ctx, a.RunID)
	if err != nil {
		return err
	}
	workerGone := false
	keep := func(path string) error {
		if !a.KeepCheckout(path) {
			return nil
		}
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
	keptWork := ""
	if keepWork && !restart {
		keptWork = s.unfinishedTaskWork(ctx, a.RunID, *t)
	}
	// A new explicit build gets its own branch and evidence attempt, except
	// when it continues the unfinished work of this one.
	if err := marshal.SetTaskState(t, marshal.Queued); err != nil {
		return err
	}
	if keptWork != "" {
		t.KeptWork = keptWork
		if kept != nil {
			*kept = keptWork
		}
	} else {
		t.KeptWork = ""
		t.Branch = marshalTaskBranch(a.RunID, a.TaskID, rev+1)
	}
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
		s.keepFinishedReply(ctx, &a)
		if err := s.settleManualAttempt(ctx, a, true); err != nil {
			// A retained intent still needs the normal lifecycle recovery
			// path, which records the problem on the run.
			run, _, readErr := s.load(ctx, a.RunID)
			if readErr != nil || run.Operation == nil {
				return errors.Join(err, readErr)
			}
		}
		outcome := s.settledManualOutcome(ctx, a)
		if outcome == marshal.ManualInterrupted && a.Outcome == marshal.ManualStopped {
			outcome = a.Outcome
		}
		if a.Stage == "review" && (outcome == marshal.ManualInterrupted || outcome == marshal.ManualStopped) {
			if err := s.recordClosedReview(ctx, a); err != nil {
				return err
			}
		}
		if err := s.Store.FinishManualAttempt(ctx, s.ProjectID, a.RequestID, outcome, time.Now()); err != nil {
			return err
		}
	}
	s.freeStrandedManualBuilds(ctx)
	return nil
}

// keepFinishedReply notes on a build that its worker had finished when Marshal
// died, with the last it said. That is only shown: the build is not taken as
// done.
func (s *MarshalService) keepFinishedReply(ctx context.Context, a *marshal.ManualAttempt) {
	if a.Stage != "build" {
		return
	}
	run, _, err := s.load(ctx, a.RunID)
	if err != nil {
		return
	}
	if op := run.Operation; op != nil && op.TaskID == a.TaskID && op.Next != nil {
		run = *op.Next // the launch was not published yet
	}
	i := taskIndex(run, a.TaskID)
	if i < 0 || run.Tasks[i].State != marshal.Dispatched {
		return
	}
	// The attempt began before its worker, so an older record is not its own.
	saved, ok, err := s.savedResult(a.RunID, run.Tasks[i], a.Started)
	if err != nil || !ok || !saved.Ended && (saved.State != workerlog.Finished || saved.ExitCode == nil) {
		return
	}
	if a.KeepReply(boundedRedacted(saved.Reply, 500)) {
		_ = s.Store.SetManualAttemptPhase(ctx, s.ProjectID, a.RequestID, a.Phase)
	}
}

// settledManualOutcome is the outcome to record for an attempt whose owner
// process is gone, after its effects were reconciled. A build whose hand-in
// was recorded before the process died, or a review whose verdict was stored,
// finished: calling it interrupted would leave the Board showing a step that
// ended as one still waiting. Anything else was interrupted.
func (s *MarshalService) settledManualOutcome(ctx context.Context, a marshal.ManualAttempt) string {
	run, err := s.Snapshot(ctx, a.RunID)
	if err != nil {
		return marshal.ManualInterrupted
	}
	i := taskIndex(run, a.TaskID)
	if i < 0 {
		return marshal.ManualInterrupted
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
	return marshal.ManualInterrupted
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

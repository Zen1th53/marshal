package app

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"slices"

	"github.com/Zen1th53/marshal/internal/model"
)

const manualHandInStep = "hand-in check"

// RunLongStep names the Manual step holding the run's writer, or an active
// task review when the writer is free. A worker runs outside the writer until
// its hand-in is collected.
func (s *MarshalService) RunLongStep(runID string) string {
	return s.runWriter(runID).longStepNow()
}

// WaitManualSafePoint waits for the end of the running Manual step. Applying
// an order still takes the writer, so a new step can safely take it first.
func (s *MarshalService) WaitManualSafePoint(ctx context.Context, runID string) error {
	w := s.runWriter(runID)
	for {
		w.stateMu.Lock()
		done := w.longStepDone
		w.stateMu.Unlock()
		if done == nil {
			return ctx.Err()
		}
		select {
		case <-done:
		case <-ctx.Done():
			return ctx.Err()
		}
	}
}

// ManualReviewWait identifies a task review that must finish before another
// operation can change that task.
type ManualReviewWait struct{ Task string }

func (e *ManualReviewWait) Error() string { return fmt.Sprintf("waits for the review of %s", e.Task) }

func (w *runWriter) reviewBlocker(task string) error {
	w.stateMu.Lock()
	defer w.stateMu.Unlock()
	if w.reviews[task].done != nil {
		return &ManualReviewWait{Task: task}
	}
	return nil
}

type runTaskReview struct {
	done   chan struct{}
	cancel context.CancelCauseFunc
}

func (w *runWriter) beginReview(task string, cancel context.CancelCauseFunc) func() {
	w.stateMu.Lock()
	if w.reviews == nil {
		w.reviews = make(map[string]runTaskReview)
	}
	done := make(chan struct{})
	w.reviews[task] = runTaskReview{done: done, cancel: cancel}
	w.updateLongStepDone()
	w.stateMu.Unlock()
	return func() {
		w.stateMu.Lock()
		delete(w.reviews, task)
		w.signalReviewChange()
		close(done)
		w.updateLongStepDone()
		w.stateMu.Unlock()
	}
}

func (w *runWriter) cancelTaskReview(task string) {
	w.stateMu.Lock()
	cancel := w.reviews[task].cancel
	w.stateMu.Unlock()
	if cancel != nil {
		cancel(nil)
	}
}

// errReviewStoppedByOwner is why a review ended when the owner pressed Stop.
var errReviewStoppedByOwner = errors.New("you stopped the review")

// StopReviews is the owner's Stop for the reviews of a run that he has just
// stopped: each reviewer ends with its whole process group, its hand-in stays
// as it is, and Continue has it reviewed again. It returns their tasks.
func (s *MarshalService) StopReviews(runID string) (tasks []string) {
	w := s.runWriter(runID)
	w.stateMu.Lock()
	defer w.stateMu.Unlock()
	for task, review := range w.reviews {
		review.cancel(errReviewStoppedByOwner)
		tasks = append(tasks, task)
	}
	slices.Sort(tasks)
	return tasks
}

// ReviewingManualTask reports whether this exact run and task have an active
// Manual review in the runtime.
func (s *MarshalService) ReviewingManualTask(runID, task string) bool {
	return s.runWriter(runID).reviewBlocker(task) != nil
}

// WaitManualTaskReview waits for the current review of a saved order's task.
func (s *MarshalService) WaitManualTaskReview(ctx context.Context, runID, task string) error {
	w := s.runWriter(runID)
	w.stateMu.Lock()
	done := w.reviews[task].done
	w.stateMu.Unlock()
	if done != nil {
		select {
		case <-done:
		case <-ctx.Done():
		}
	}
	return ctx.Err()
}

// ManualLongStepWords is the step as the owner reads it in "saved; applies
// when <command> finishes".
func ManualLongStepWords(step string) string {
	switch step {
	case "review", "accept-unreviewed":
		return "the review"
	case "merge":
		return "the merge"
	case "check":
		return "the final check"
	case "close":
		return "the close"
	case "drop":
		return "the drop"
	case "":
		return "the running command"
	}
	return "the " + step
}

type deferredOwnerApplyKey struct{}

// WithDeferredOwnerApply marks the application of an owner's chat order that
// was saved during a running step and is applied at its safe point. Such an application waits for the run's writer, as an order does,
// and is never refused as busy. It grants no authority of its own: the order
// carries the owner's chat origin (WithMarshalChatOrder) as it did when saved.
func WithDeferredOwnerApply(ctx context.Context) context.Context {
	return context.WithValue(ctx, deferredOwnerApplyKey{}, true)
}

// DeferredOwnerApply reports whether ctx is the application of a saved order.
func DeferredOwnerApply(ctx context.Context) bool {
	on, _ := ctx.Value(deferredOwnerApplyKey{}).(bool)
	return on
}

type deferredOwnerRunKey struct{}

// WithDeferredOwnerRun binds the application of a saved new-task order to the
// run it was saved for: the task joins that run or the order is refused, and
// it is never added to whichever run is open when it is applied.
func WithDeferredOwnerRun(ctx context.Context, runID string) context.Context {
	return context.WithValue(ctx, deferredOwnerRunKey{}, runID)
}

// DeferredOwnerRun is the run a saved order is bound to, or "".
func DeferredOwnerRun(ctx context.Context) string {
	runID, _ := ctx.Value(deferredOwnerRunKey{}).(string)
	return runID
}

// ManualGoalRunID is the open run of the project's Manual goal: the run a new
// order's task joins. It is "" when there is no goal or no open run.
func (r *Runtime) ManualGoalRunID(ctx context.Context, s *MarshalService) (string, error) {
	goal, err := r.ManualGoal(ctx)
	if errors.Is(err, model.ErrGoalNotFound) {
		return "", nil
	}
	if err != nil {
		return "", err
	}
	runID, err := s.Store.ManualGoalRun(ctx, s.ProjectID, manualGoalBinding(goal))
	if errors.Is(err, sql.ErrNoRows) {
		return "", nil
	}
	return runID, err
}

type deferredOwnerStartedKey struct{}

// WithDeferredOwnerStarted lets the caller of a saved order's application
// learn the moment that application holds the run's writer and begins to
// change the run. Until then a stop or crash changed nothing, so the order
// can simply be applied again; from then on it cannot be repeated blindly.
func WithDeferredOwnerStarted(ctx context.Context, started func()) context.Context {
	return context.WithValue(ctx, deferredOwnerStartedKey{}, started)
}

// noteDeferredOwnerStarted tells the application's caller, if it asked, that
// the application now holds the run's writer.
func noteDeferredOwnerStarted(ctx context.Context) {
	if started, _ := ctx.Value(deferredOwnerStartedKey{}).(func()); started != nil {
		started()
	}
}

type deferredBoardStartKey struct{}

// WithDeferredBoardStart makes the durable running record a prerequisite for
// applying a saved Board command.
func WithDeferredBoardStart(ctx context.Context, start func() error) context.Context {
	return context.WithValue(ctx, deferredBoardStartKey{}, start)
}

func startDeferredBoardCommand(ctx context.Context) error {
	if start, _ := ctx.Value(deferredBoardStartKey{}).(func() error); start != nil {
		return start()
	}
	return nil
}

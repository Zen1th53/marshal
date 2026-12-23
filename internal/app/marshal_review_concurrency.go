package app

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"sync"

	"github.com/Zen1th53/marshal/internal/marshal"
)

type reviewWriterContextKey struct{}
type reviewChargeProviderKey struct{}

var errReviewCapacity = errors.New("all review slots are in use")

func (s *MarshalService) reviewCap(ctx context.Context, run marshal.Run) int {
	_, cap := marshal.EffectiveWorkerLimits(run.Settings)
	_, currentCap := marshal.EffectiveWorkerLimits(s.projectSettingsSnapshot(ctx, run.Settings))
	cap = min(cap, currentCap)
	return s.hostLaneCap(run, cap)
}

// hostLaneCap is the number of workers or reviews this run may have at once:
// configured, or fewer in Auto while the host is hot. In Manual the owner
// decides, so the host only warns (warnManualHost) and nothing is lowered.
func (s *MarshalService) hostLaneCap(run marshal.Run, configured int) int {
	if s.LaneCap == nil || run.Settings.EffectiveWorkMode() == marshal.WorkModeManual {
		return configured
	}
	if n := s.LaneCap(configured); n > 0 {
		return min(configured, n)
	}
	return configured
}

// signalReviewChange requires stateMu.
func (w *runWriter) signalReviewChange() {
	if w.reviewChanged != nil {
		close(w.reviewChanged)
		w.reviewChanged = nil
	}
}

// waitReviewSlot holds the writer on entry and return. Only the next request
// can take a slot, and it keeps the writer until runReviewTurns registers it.
func (s *MarshalService) waitReviewSlot(ctx context.Context, w *runWriter, runID string, attempt marshal.ManualAttempt) error {
	w.reviewQueue = append(w.reviewQueue, attempt.RequestID)
	defer func() {
		i := slices.Index(w.reviewQueue, attempt.RequestID)
		w.reviewQueue = slices.Delete(w.reviewQueue, i, i+1)
		w.stateMu.Lock()
		w.signalReviewChange()
		w.stateMu.Unlock()
	}()
	for {
		if err := ctx.Err(); err != nil {
			return err
		}
		run, _, err := s.load(ctx, runID)
		if err != nil {
			return err
		}
		cap := s.reviewCap(ctx, run)
		w.stateMu.Lock()
		if w.reviewQueue[0] == attempt.RequestID && w.reviews[attempt.TaskID].done == nil && len(w.reviews) < cap {
			w.stateMu.Unlock()
			return nil
		}
		if w.reviewChanged == nil {
			w.reviewChanged = make(chan struct{})
		}
		changed := w.reviewChanged
		w.stateMu.Unlock()
		w.mu.Unlock()
		select {
		case <-changed:
		case <-ctx.Done():
		}
		w.mu.Lock()
	}
}

// runReviewTurns is entered with the writer held by the caller. It releases
// it only for model work and reclaims it before any verdict can be saved.
func (s *MarshalService) runReviewTurns(ctx context.Context, run marshal.Run, taskID string, turns func(context.Context) error) error {
	w, _ := ctx.Value(reviewWriterContextKey{}).(*runWriter)
	if w == nil {
		return turns(ctx)
	}
	// Requested reviews already took a slot under this same writer.
	if !requestedReview(ctx) {
		cap := s.reviewCap(ctx, run)
		w.stateMu.Lock()
		_, busy := w.reviews[taskID]
		full := len(w.reviews) >= cap
		w.stateMu.Unlock()
		if busy {
			return &ManualReviewWait{Task: taskID}
		}
		if full {
			return fmt.Errorf("%w (worker cap %d)", errReviewCapacity, cap)
		}
	}
	ctx, cancel := context.WithCancelCause(ctx)
	defer cancel(nil)
	finish := w.beginReview(taskID, cancel)
	if run.Settings.EffectiveWorkMode() != marshal.WorkModeManual {
		// A Stop from before this review was listed did not find it.
		if current, _, err := s.readRun(ctx, marshalRunID(run)); err == nil && current.CommandFence != run.CommandFence {
			cancel(errReviewStoppedByOwner)
		}
	}
	w.mu.Unlock()
	defer func() {
		w.mu.Lock()
		finish()
	}()
	err := turns(ctx)
	if cause := context.Cause(ctx); errors.Is(cause, errReviewStoppedByOwner) {
		return cause // whatever the reviewer said while it was ended
	}
	if err != nil {
		return err
	}
	return ctx.Err()
}

// reviewBatch runs automatic review turns side by side. The caller holds the
// writer on entry and exit. Each review acquires it for its own state changes.
func (s *MarshalService) reviewBatch(ctx context.Context, run marshal.Run, tasks []string, review func(context.Context, string) error) error {
	w, _ := ctx.Value(runWriterContextKey{}).(*runWriter)
	if w == nil {
		for _, id := range tasks {
			if err := review(ctx, id); err != nil {
				return fmt.Errorf("review %s: %w", id, err)
			}
		}
		return nil
	}
	for len(tasks) > 0 {
		n := min(len(tasks), s.reviewCap(ctx, run))
		batch := tasks[:n]
		errs := make([]error, n)
		ctx := context.WithValue(ctx, reviewWriterContextKey{}, w)
		var workers sync.WaitGroup
		w.mu.Unlock()
		for i, id := range batch {
			workers.Go(func() {
				w.mu.Lock()
				defer w.mu.Unlock()
				if err := review(ctx, id); err != nil {
					errs[i] = fmt.Errorf("review %s: %w", id, err)
				}
			})
		}
		workers.Wait()
		w.mu.Lock()
		if err := errors.Join(errs...); err != nil {
			return err
		}
		tasks = tasks[n:]
	}
	return nil
}

package app

import (
	"context"
	"errors"
	"fmt"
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
	if s.LaneCap != nil {
		if hostCap := s.LaneCap(cap); hostCap > 0 {
			cap = min(cap, hostCap)
		}
	}
	return cap
}

// runReviewTurns is entered with the writer held by the caller. It releases
// it only for model work and reclaims it before any verdict can be saved.
func (s *MarshalService) runReviewTurns(ctx context.Context, run marshal.Run, taskID string, turns func(context.Context) error) error {
	w, _ := ctx.Value(reviewWriterContextKey{}).(*runWriter)
	if w == nil {
		return turns(ctx)
	}
	cap := s.reviewCap(ctx, run)
	w.stateMu.Lock()
	if _, busy := w.reviews[taskID]; busy {
		w.stateMu.Unlock()
		return &ManualReviewWait{Task: taskID}
	}
	if len(w.reviews) >= cap {
		w.stateMu.Unlock()
		return fmt.Errorf("%w (worker cap %d)", errReviewCapacity, cap)
	}
	w.stateMu.Unlock()
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	finish := w.beginReview(taskID, cancel)
	w.mu.Unlock()
	defer func() {
		w.mu.Lock()
		finish()
	}()
	if err := turns(ctx); err != nil {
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

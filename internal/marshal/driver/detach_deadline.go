package driver

import (
	"context"
	"errors"
	"fmt"
	"time"
)

// FollowUpLimit bounds Marshal's own follow-up on a hand-in (recording it,
// re-running its checks, saving it) once the attempt's time has run out. It
// applies in every edition: a check with no time limit of its own must still
// not keep a lane building forever after the deadline.
var FollowUpLimit = 10 * time.Minute

// ErrFollowUpLimit is the cause given to a follow-up stopped by FollowUpLimit.
var ErrFollowUpLimit = errors.New("Marshal stopped its follow-up on the hand-in (re-running the checks): it ran too long after the attempt's time limit")

type stopAnchorKey struct{}

// WithStopAnchor marks ctx, a context without the attempt's deadline, as the
// one whose cancellation (an owner's stop, a run cancel or a shutdown) ends
// follow-up work detached from a deadline set below it. Without an anchor a
// cancellation that comes after the deadline has passed cannot be seen.
func WithStopAnchor(ctx context.Context) context.Context {
	return context.WithValue(ctx, stopAnchorKey{}, ctx)
}

// DetachDeadline returns a context that keeps ctx's values and its
// cancellation, but not its deadline. Once a worker has finished, the
// follow-up work on its hand-in (recording it, re-running checks, saving
// it) must not be thrown away because the attempt's time ran out meanwhile.
// A stop or shutdown still ends it, also after the deadline (through the
// stop anchor), and the follow-up gets at most FollowUpLimit after the
// deadline.
func DetachDeadline(ctx context.Context) context.Context {
	if _, ok := ctx.Deadline(); !ok {
		return ctx
	}
	if err := ctx.Err(); err != nil && !errors.Is(err, context.DeadlineExceeded) {
		return ctx
	}
	anchor, _ := ctx.Value(stopAnchorKey{}).(context.Context)
	var anchorDone <-chan struct{}
	if anchor != nil {
		anchorDone = anchor.Done()
	}
	limit := FollowUpLimit
	detached, cancel := context.WithCancelCause(context.WithoutCancel(ctx))
	go func() {
		select {
		case <-ctx.Done():
		case <-detached.Done():
			return
		}
		if !errors.Is(ctx.Err(), context.DeadlineExceeded) {
			cancel(context.Cause(ctx))
			return
		}
		bound := time.NewTimer(limit)
		defer bound.Stop()
		for {
			select {
			case <-anchorDone:
				if !errors.Is(anchor.Err(), context.DeadlineExceeded) {
					cancel(context.Cause(anchor))
					return
				}
				// The anchor's own deadline is not a stop: only the bound applies.
				anchorDone = nil
			case <-bound.C:
				cancel(fmt.Errorf("%w (limit %s)", ErrFollowUpLimit, limit))
				return
			case <-detached.Done():
				return
			}
		}
	}()
	return detached
}

// followUpStopped returns the plain reason a detached follow-up was cut, or "".
func followUpStopped(ctx context.Context) string {
	if cause := context.Cause(ctx); errors.Is(cause, ErrFollowUpLimit) {
		return cause.Error()
	}
	return ""
}

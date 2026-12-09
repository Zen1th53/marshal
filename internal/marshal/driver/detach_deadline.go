package driver

import (
	"context"
	"errors"
)

// DetachDeadline returns a context that keeps ctx's values and its
// cancellation, but not its deadline. Once a worker has finished, the
// follow-up work on its hand-in (recording it, re-running checks, saving
// it) must not be thrown away because the attempt's time ran out meanwhile;
// a stop or shutdown still ends it.
func DetachDeadline(ctx context.Context) context.Context {
	if _, ok := ctx.Deadline(); !ok {
		return ctx
	}
	if err := ctx.Err(); err != nil && !errors.Is(err, context.DeadlineExceeded) {
		return ctx
	}
	detached, cancel := context.WithCancelCause(context.WithoutCancel(ctx))
	go func() {
		<-ctx.Done()
		if !errors.Is(ctx.Err(), context.DeadlineExceeded) {
			cancel(context.Cause(ctx))
		}
	}()
	return detached
}

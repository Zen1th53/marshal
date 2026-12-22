package app

import (
	"context"
	"time"
)

const QuotaResumeCheckEvery = time.Minute

// QuotaResumeWait can replace the normal timer in deterministic tests.
type QuotaResumeWait func(context.Context, time.Time) bool

// DefaultQuotaResumeWait waits for the next quota poll, capped by the reset.
func DefaultQuotaResumeWait(ctx context.Context, until time.Time) bool {
	delay := QuotaResumeCheckEvery
	if !until.IsZero() {
		if remaining := time.Until(until); remaining > 0 && remaining < delay {
			delay = remaining
		}
	}
	timer := time.NewTimer(delay)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return false
	case <-timer.C:
		return true
	}
}

// AwaitQuotaResume polls for a free provider or the reset time and invokes
// resume at most once, and never after ctx has ended. Its caller owns the goroutine and cancellation scope.
func AwaitQuotaResume(ctx context.Context, until time.Time, now func() time.Time, wait QuotaResumeWait, providerFree func() bool, resume func(context.Context)) bool {
	if now == nil {
		now = time.Now
	}
	if wait == nil {
		wait = DefaultQuotaResumeWait
	}
	if providerFree == nil {
		providerFree = func() bool { return false }
	}
	// A clock without the monotonic part goes on while the computer sleeps.
	until = until.Round(0)
	for {
		if ctx.Err() != nil {
			return false
		}
		if providerFree() || (!until.IsZero() && !now().Before(until)) {
			if resume != nil {
				resume(ctx)
			}
			return true
		}
		if !wait(ctx, until) {
			return false
		}
	}
}

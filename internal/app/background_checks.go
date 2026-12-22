package app

import (
	"context"
	"errors"
	"sync"
	"time"
)

// backgroundCheckStopLimit bounds how long closing a runtime waits for its
// background checks: a check gets a grace period to exit before it is killed,
// and its checkout is removed afterwards.
const backgroundCheckStopLimit = 30 * time.Second

var errBackgroundChecksRunning = errors.New("a background check did not stop in time; its checkout may remain registered in the repository")

// backgroundChecks owns the checks MARSHAL runs beside a run: the check of a
// task's base at dispatch and the owner's check of a hand-in. Each registers a
// temporary worktree in the project's repository, so whoever closes the
// runtime must be able to stop them and wait until they no longer write there.
type backgroundChecks struct {
	mu      sync.Mutex
	stopped bool
	running map[*backgroundCheck]struct{}
}

type backgroundCheck struct {
	cancel context.CancelFunc
	done   chan struct{}
}

// start runs check in the background. It outlives ctx, whose values it keeps,
// and is cancelled by stop. It reports false, running nothing, after stop. A
// nil receiver (a service composed without an owner) runs the check unowned.
func (b *backgroundChecks) start(ctx context.Context, check func(context.Context)) bool {
	ctx = context.WithoutCancel(ctx)
	if b == nil {
		go check(ctx)
		return true
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.stopped {
		return false
	}
	ctx, cancel := context.WithCancel(ctx)
	c := &backgroundCheck{cancel: cancel, done: make(chan struct{})}
	if b.running == nil {
		b.running = map[*backgroundCheck]struct{}{}
	}
	b.running[c] = struct{}{}
	go func() {
		defer close(c.done)
		defer func() {
			cancel()
			b.mu.Lock()
			delete(b.running, c)
			b.mu.Unlock()
		}()
		check(ctx)
	}()
	return true
}

// wait returns once every check running now has ended, or with ctx's error.
func (b *backgroundChecks) wait(ctx context.Context) error {
	if b == nil {
		return nil
	}
	b.mu.Lock()
	running := make([]*backgroundCheck, 0, len(b.running))
	for c := range b.running {
		running = append(running, c)
	}
	b.mu.Unlock()
	for _, c := range running {
		select {
		case <-c.done:
		case <-ctx.Done():
			return ctx.Err()
		}
	}
	return nil
}

// stop refuses new checks, cancels the running ones and waits for them.
func (b *backgroundChecks) stop(limit time.Duration) error {
	b.mu.Lock()
	b.stopped = true
	for c := range b.running {
		c.cancel()
	}
	b.mu.Unlock()
	ctx, cancel := context.WithTimeout(context.Background(), limit)
	defer cancel()
	if b.wait(ctx) != nil {
		return errBackgroundChecksRunning
	}
	return nil
}

// reopen admits checks again after a close that was refused.
func (b *backgroundChecks) reopen() {
	b.mu.Lock()
	b.stopped = false
	b.mu.Unlock()
}

func (s *MarshalService) ownedChecks() *backgroundChecks {
	if s.runtime != nil {
		return &s.runtime.backgroundChecks
	}
	return s.backgroundChecks
}

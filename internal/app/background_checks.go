package app

import (
	"context"
	"errors"
	"slices"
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

// errCheckStoppedByOwner is why a background check ended when the owner pressed
// Stop. A check cut by closing the runtime has no such cause.
var errCheckStoppedByOwner = errors.New("You stopped the check while Marshal tried it, so nothing was changed.")

type backgroundCheck struct {
	task   string // whose result the owner's check is about, "" for any other
	cancel context.CancelCauseFunc
	done   chan struct{}
}

// start runs check in the background. It outlives ctx, whose values it keeps,
// and is cancelled by stop. It reports false, running nothing, after stop. A
// nil receiver (a service composed without an owner) runs the check unowned.
func (b *backgroundChecks) start(ctx context.Context, check func(context.Context)) bool {
	return b.startFor(ctx, "", check)
}

// startFor is start for the owner's check of task's result.
func (b *backgroundChecks) startFor(ctx context.Context, task string, check func(context.Context)) bool {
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
	ctx, cancel := context.WithCancelCause(ctx)
	c := &backgroundCheck{task: task, cancel: cancel, done: make(chan struct{})}
	if b.running == nil {
		b.running = map[*backgroundCheck]struct{}{}
	}
	b.running[c] = struct{}{}
	go func() {
		defer close(c.done)
		defer func() {
			cancel(nil)
			b.mu.Lock()
			delete(b.running, c)
			b.mu.Unlock()
		}()
		check(ctx)
	}()
	return true
}

// track lets stopByOwner end, and closing wait for, a check of task that runs
// inside the caller's own step. The caller calls done when it has ended.
func (b *backgroundChecks) track(ctx context.Context, task string) (_ context.Context, done func()) {
	ctx, cancel := context.WithCancelCause(ctx)
	if b == nil {
		return ctx, func() { cancel(nil) }
	}
	c := &backgroundCheck{task: task, cancel: cancel, done: make(chan struct{})}
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.stopped {
		cancel(nil)
	}
	if b.running == nil {
		b.running = map[*backgroundCheck]struct{}{}
	}
	b.running[c] = struct{}{}
	return ctx, func() {
		cancel(nil)
		b.mu.Lock()
		delete(b.running, c)
		b.mu.Unlock()
		close(c.done)
	}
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
		c.cancel(nil)
	}
	b.mu.Unlock()
	ctx, cancel := context.WithTimeout(context.Background(), limit)
	defer cancel()
	if b.wait(ctx) != nil {
		return errBackgroundChecksRunning
	}
	return nil
}

// stopByOwner ends the checks that run now, each with its whole process group,
// and names the tasks whose result the owner's own checks were about. Later
// checks start as before.
func (b *backgroundChecks) stopByOwner() (tasks []string) {
	b.mu.Lock()
	defer b.mu.Unlock()
	for c := range b.running {
		c.cancel(errCheckStoppedByOwner)
		if c.task != "" && !slices.Contains(tasks, c.task) {
			tasks = append(tasks, c.task)
		}
	}
	slices.Sort(tasks)
	return tasks
}

// StopChecks is the owner's Stop for the checks that run beside the runs: no
// Manual step holds them. It returns the tasks whose check was stopped.
func (r *Runtime) StopChecks() []string {
	if r == nil {
		return nil
	}
	return r.backgroundChecks.stopByOwner()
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

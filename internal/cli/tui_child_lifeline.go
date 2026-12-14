package cli

import (
	"context"
	"errors"
	"os"
	"os/signal"
	"sync"
	"syscall"
	"time"
)

var errTerminalShutdown = errors.New("terminal shutdown signal")

// Only HUP and TERM end a supervised session from its launcher. Interrupts
// and ordinary caller cancellation retain their existing attach behavior.
func withTerminalShutdown(parent context.Context) (context.Context, func()) {
	signals, stop := signal.NotifyContext(context.Background(), syscall.SIGHUP, syscall.SIGTERM)
	ctx, cancel := context.WithCancelCause(parent)
	unlink := context.AfterFunc(signals, func() { cancel(errTerminalShutdown) })
	return ctx, func() {
		unlink()
		stop()
		cancel(nil)
	}
}

// The in-tmux control centre runs under a small shell wrapper in its pane
// (prepareTUIChild). When the pane or its session goes away (tmux
// kill-session, a closed window) the child must go too: it holds the project
// and the Web Board's port, so a survivor blocks the next launch.
const (
	// tuiChildParentPoll is how often the child checks that its pane's shell
	// is still its parent. A reparented child has lost its pane.
	tuiChildParentPoll = time.Second
	// tuiChildExitGrace bounds the orderly shutdown after the pane is gone.
	// Past it the process exits anyway rather than linger without a pane.
	tuiChildExitGrace = 15 * time.Second
	// tuiChildHangupStatus is the shell's status for a process ended by SIGHUP.
	tuiChildHangupStatus = 128 + int(syscall.SIGHUP)
)

// tuiChildExit ends the process when the orderly shutdown overruns; tests
// replace it.
var tuiChildExit = os.Exit

// watchTUIChildLifeline returns ctx cancelled once the control centre's pane
// is gone: on SIGHUP, or when the process that started it (the pane's shell)
// is no longer its parent. stop releases the watch.
func watchTUIChildLifeline(ctx context.Context) (context.Context, func()) {
	hup := make(chan os.Signal, 1)
	signal.Notify(hup, syscall.SIGHUP)
	ctx, stop := watchLifeline(ctx, hup, os.Getppid, tuiChildParentPoll, tuiChildExitGrace, func() { tuiChildExit(tuiChildHangupStatus) })
	return ctx, func() {
		signal.Stop(hup)
		stop()
	}
}

// watchLifeline cancels the returned context when hup delivers or ppid stops
// returning the parent it returned first. After a cancel it calls overrun
// unless stop is called within grace.
func watchLifeline(parent context.Context, hup <-chan os.Signal, ppid func() int, poll, grace time.Duration, overrun func()) (context.Context, func()) {
	ctx, cancel := context.WithCancel(parent)
	done := make(chan struct{})
	first := ppid()
	go func() {
		ticker := time.NewTicker(poll)
		defer ticker.Stop()
		for lost := false; !lost; {
			select {
			case <-done:
				return
			case <-parent.Done():
				if !errors.Is(context.Cause(parent), errTerminalShutdown) {
					return
				}
				lost = true
			case <-hup:
				lost = true
			case <-ticker.C:
				lost = ppid() != first
			}
		}
		cancel()
		timer := time.NewTimer(grace)
		defer timer.Stop()
		select {
		case <-done:
		case <-timer.C:
			overrun()
		}
	}()
	var once sync.Once
	return ctx, func() {
		once.Do(func() { close(done) })
		cancel()
	}
}

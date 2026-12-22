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

// Only HUP and TERM mean that the terminal goes away. Interrupts and ordinary
// caller cancellation keep their own meaning.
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

const (
	// windowExitGrace bounds the orderly end of a window whose terminal was
	// closed. Past it the process exits anyway rather than linger unseen.
	windowExitGrace = 15 * time.Second
	// hangupStatus is a shell's status for a process ended by SIGHUP.
	hangupStatus = 128 + int(syscall.SIGHUP)
)

// endWithTerminal returns ctx cancelled once this terminal is gone. The work
// goes on in the background Marshal; only the window ends.
func endWithTerminal(ctx context.Context) (context.Context, func()) {
	alwaysHere := func() int { return 0 }
	return watchLifeline(ctx, nil, alwaysHere, windowExitGrace, windowExitGrace, func() { os.Exit(hangupStatus) })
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

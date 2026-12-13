package tui

import (
	"context"
	"crypto/rand"
	"time"

	"github.com/Zen1th53/marshal/internal/app"
)

type hostFailureExchange func(context.Context, *app.CommandFailureUpdate) (app.CommandFailureState, error)

type hostBoardFailure struct {
	wake       chan struct{}
	terminalID string
	nextNumber uint64
	pending    []app.CommandFailureUpdate // guarded by Workspace.mu, including the in-flight update
}

func (f *hostBoardFailure) enqueue(update app.CommandFailureUpdate) {
	f.nextNumber++
	update.TerminalID = f.terminalID
	update.UpdateNumber = f.nextNumber
	f.pending = append(f.pending, update)
	select {
	case f.wake <- struct{}{}:
	default:
	}
}

// watchHostBoardFailure exchanges status off the paint and input loops. The
// queue preserves the order of this terminal's reports and dismissals.
func (w *Workspace) watchHostBoardFailure(exchange hostFailureExchange) {
	host := &hostBoardFailure{wake: make(chan struct{}, 1), terminalID: rand.Text()}
	w.mu.Lock()
	w.hostFailure = host
	w.mu.Unlock()
	w.startBackground(w.workers.context(), func(ctx context.Context) {
		tick := time.NewTicker(500 * time.Millisecond)
		defer tick.Stop()
		var observed app.CommandFailureState
		var lastReport uint64
		for ctx.Err() == nil {
			w.mu.Lock()
			var update *app.CommandFailureUpdate
			if len(host.pending) > 0 {
				next := host.pending[0]
				update = &next
			}
			w.mu.Unlock()
			if update != nil && update.Text == "" && update.DismissSequence == 0 {
				// The preceding report was acknowledged before this dismissal
				// reached the head of the queue.
				update.DismissSequence = lastReport
			}
			requestCtx, cancel := context.WithTimeout(ctx, time.Second)
			state, err := exchange(requestCtx, update)
			cancel()
			if err != nil || (update != nil && state.Receipt.UpdateNumber != update.UpdateNumber) {
				select {
				case <-ctx.Done():
					return
				case <-tick.C:
					continue
				}
			}

			w.mu.Lock()
			if update != nil {
				host.pending[0] = app.CommandFailureUpdate{}
				host.pending = host.pending[1:]
				if update.Text != "" {
					lastReport = state.Receipt.ReportSequence
				}
			}
			changed := false
			more := len(host.pending) > 0
			state.Receipt = app.CommandFailureReceipt{}
			if !more && (state != observed || update != nil) {
				changed = w.commandFailure.text != state.Text
				if changed && state.Text == "" {
					w.ackCommandFailureLocked()
				}
				w.commandFailure = commandFailure{sequence: state.Sequence, text: state.Text}
			}
			observed = state
			w.mu.Unlock()
			if changed {
				w.requestRepaint()
			}
			if !more {
				select {
				case <-ctx.Done():
					return
				case <-host.wake:
				case <-tick.C:
				}
			}
		}
	})
}

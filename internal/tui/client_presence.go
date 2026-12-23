package tui

import (
	"context"
	"errors"
	"time"

	"github.com/Zen1th53/marshal/internal/app"
	"github.com/Zen1th53/marshal/internal/app/control"
	"github.com/google/uuid"
)

const (
	// clientLeaveWait bounds the last word to the host, so that a host that
	// hangs does not hold up the terminal.
	clientLeaveWait = time.Second
	clientJoinRetry = 2 * time.Second
	clientStoreLook = 2 * time.Second
	clientJoinWait  = 5 * time.Second
	clientStopWait  = 5 * time.Second
)

// errOwnerCancelled is why a command's context ends when the owner pressed
// Ctrl+C. Any other end only means that this window goes.
var errOwnerCancelled = errors.New("cancelled by the owner")

// joinHost tells the host that this window is open, for as long as it is, and
// at its end that it left. A window that is killed cannot say so; then its lease
// ends by itself. Nothing in the host stops because a window left.
func (w *Workspace) joinHost(client control.Client) {
	sessions, ok := client.(control.SessionClient)
	if !ok || w.runtime == nil {
		return
	}
	id := control.Ref("terminal-" + uuid.NewString())
	project := w.runtime.ProjectIdentity()
	join := func(ctx context.Context, wait time.Duration) *control.ClientLease {
		call, cancel := context.WithTimeout(ctx, wait)
		defer cancel()
		reply, err := sessions.SessionOperation(call, control.SessionCommand{ProjectID: project, Operation: control.ClientJoined{Client: id, Kind: control.ClientTerminal}})
		if err != nil {
			return nil
		}
		return reply.Lease
	}
	others := func(ctx context.Context) int {
		if lease := join(ctx, quitHostWait); lease != nil {
			return lease.Others
		}
		return 0
	}
	w.otherTerminals.Store(&others)
	// One goroutine for both, so that a late renewal cannot follow the leave.
	w.startBackground(w.workers.context(), func(ctx context.Context) {
		asked := false
		for ctx.Err() == nil {
			asked = true
			wait := clientJoinRetry
			if lease := join(ctx, clientJoinWait); lease != nil {
				wait = max(clientJoinRetry, min(time.Until(lease.RenewBefore), time.Minute))
			}
			select {
			case <-ctx.Done():
			case <-time.After(wait):
			}
		}
		if !asked {
			return
		}
		last, cancel := context.WithTimeout(context.WithoutCancel(ctx), clientLeaveWait)
		defer cancel()
		_, _ = sessions.SessionOperation(last, control.SessionCommand{RequestID: uuid.NewString(), ProjectID: project, Operation: control.ClientLeft{Client: id}})
	})
	// The host and the other windows write to the same store. This one shows
	// what they chose, for example the work mode, without a key pressed here.
	w.startBackground(w.workers.context(), func(ctx context.Context) {
		var changes boardChanges
		tick := time.NewTicker(clientStoreLook)
		defer tick.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-tick.C:
				if changes.changed(ctx, w.store) {
					w.refreshBoardSettings(ctx)
				}
			}
		}
	})
}

// hostStageStop ends this window's wait for a Manual step. The step itself goes
// on in the host, unless the owner cancelled the command.
func (w *Workspace) hostStageStop(ctx context.Context, e app.CommandEnvelope, cancel context.CancelFunc) context.CancelFunc {
	return func() {
		defer cancel()
		if !errors.Is(context.Cause(ctx), errOwnerCancelled) {
			return
		}
		call, done := context.WithTimeout(context.WithoutCancel(ctx), clientStopWait)
		defer done()
		if err := w.stopManualAttempt(call, e.TargetID, e.IdempotencyKey); err != nil && !errors.Is(err, errManualAttemptFinished) {
			w.RecordActivity("Marshal could not stop the step in its host, so it may still be running: " + err.Error())
		}
	}
}

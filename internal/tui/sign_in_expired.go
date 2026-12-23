package tui

import (
	"context"

	"github.com/Zen1th53/marshal/internal/app"
	"github.com/Zen1th53/marshal/internal/marshal"
	"github.com/Zen1th53/marshal/internal/netpolicy"
)

// watchSignInExpired looks whether a running Claude worker met an expired
// sign-in. A worker's connection belongs to its own process, so what it met is
// read from the project. Only the governed edition reads the sign-in.
func (w *Workspace) watchSignInExpired(ctx context.Context) {
	if marshal.ManualSafeguardsOptional || w.runtime == nil {
		return
	}
	claude := false
	for _, a := range w.runningWorkers() {
		claude = claude || a.Provider == "claude"
	}
	if !claude {
		return
	}
	rows, err := w.runtime.OperatorEgressStatus(ctx)
	if err != nil {
		return
	}
	for _, row := range rows {
		if row.SignInExpired && row.TaskID != "" {
			_ = w.deliverEgressAlert(app.EgressAlert{RunID: row.RunID, ParentRunID: row.ParentRunID, TaskID: row.TaskID, Worker: row.Worker,
				Kind: app.AlertClaudeSignInExpired, State: "waiting", Message: netpolicy.ClaudeSignInExpiredMessage})
		}
	}
}

// noteSignInExpired keeps the alert about an expired Claude sign-in. Only the
// owner can renew it, so it waits for them on the Board; there is nothing to
// allow or refuse.
func (w *Workspace) noteSignInExpired(alert app.EgressAlert) {
	if alert.Kind == app.AlertClaudeSignInExpired && alert.TaskID != "" {
		w.signInExpired.Store(&alert)
	}
}

// signInExpiredNow is the line that asks for the renewal, "" for none. It lasts
// as long as the worker that met the expired sign-in runs.
func (w *Workspace) signInExpiredNow() string {
	if w.followsHost() {
		return w.attached.now().Faults.SignIn
	}
	alert := w.signInExpired.Load()
	if alert == nil {
		return ""
	}
	w.live.mu.Lock()
	defer w.live.mu.Unlock()
	for _, a := range w.live.byID {
		if alertMatchesWorker(*alert, a) {
			return a.TaskID + ": " + alert.Message
		}
	}
	return ""
}

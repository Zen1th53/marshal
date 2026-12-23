package tui

import "github.com/Zen1th53/marshal/internal/app"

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

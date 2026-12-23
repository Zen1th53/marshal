package tui

import (
	"time"

	"github.com/Zen1th53/marshal/internal/app"
)

// Only the Marshal that has the work asks the installed programs for their
// version and sign-in. An attached window has no such checks of its own: it
// shows the ones the host wrote to its view.

// providerCheck is the last check of provider, from wherever it runs.
func (w *Workspace) providerCheck(rt *app.Runtime, provider string) app.ProviderCheck {
	if !w.attachedWindow() {
		return rt.ProviderCheckSnapshot(provider)
	}
	check := w.attached.now().Checks[provider]
	if provider != "codex" {
		return check
	}
	// This window looks itself when its terminal ran the sign-in program or the
	// owner asked to check again. The newer answer of the two counts.
	if seen, ok := GetAuthPreflightObservation(provider, 0); ok && seen.ObservedAt.After(check.Auth.ObservedAt) {
		switch status := app.ProviderAuthStatus(seen.Status); status {
		case app.AuthStatusSignedIn, app.AuthStatusNotSignedIn:
			check.Auth = app.ProviderAuthObservation{Provider: provider, Status: status, Reason: seen.Reason, Source: seen.Source, ObservedAt: seen.ObservedAt}
			if status == app.AuthStatusNotSignedIn {
				check.SignedOutAt = seen.ObservedAt
			}
		}
	}
	return check
}

// providerChecksOn reports whether anybody checks the providers of this window.
func (w *Workspace) providerChecksOn(rt *app.Runtime) bool {
	if w.attachedWindow() {
		return len(w.attached.now().Checks) > 0
	}
	return rt.ProviderChecksRun()
}

// checksToCarry are the host's checks for its attached windows; none when the
// checks are off.
func (w *Workspace) checksToCarry() map[string]app.ProviderCheck {
	if !w.runtime.ProviderChecksRun() {
		return nil
	}
	out := make(map[string]app.ProviderCheck, len(v2ProviderOrder))
	for _, name := range v2ProviderOrder {
		check := w.runtime.ProviderCheckSnapshot(name)
		// Without the clock's own reading the same check is the same text.
		for _, at := range []*time.Time{&check.CheckedAt, &check.SignedOutAt, &check.Auth.ObservedAt} {
			*at = at.Round(0)
		}
		out[name] = check
	}
	return out
}

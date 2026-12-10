package tui

import (
	"context"
	"errors"
	"strings"
	"time"

	"github.com/Zen1th53/marshal/internal/marshal/driver"
)

// A provider is marked signed out only by its CLI's own failure to start or
// authenticate: its exit and its own short error output for that launch. What
// a running worker prints or quotes (its reply, its pane, its hand-in
// records) never does. A later successful launch or answer clears the mark.

// cliAuthExitWindow bounds "failure to start or authenticate": a CLI that
// fails to sign in exits soon after it starts; one that ran longer did work.
const cliAuthExitWindow = 2 * time.Minute

// cliOwnErrorMax is the longest output read as a CLI's own error line.
const cliOwnErrorMax = 2048

// cliLaunchAuthFailure reports whether the finished handle h is its worker
// CLI's own failed sign-in: a non-zero exit with the run error or a short,
// unstructured error output that names a missing sign-in.
func cliLaunchAuthFailure(provider string, h *driver.Handle) bool {
	if h == nil {
		return false
	}
	obs, runErr, done := h.Outcome()
	if !done {
		return false
	}
	if runErr != nil && detectProviderAuthFailure(provider, runErr.Error()) {
		return true
	}
	return obs.ExitCode != 0 && cliOwnErrorLine(provider, obs.Output)
}

func cliOwnErrorLine(provider, output string) bool {
	out := strings.TrimSpace(StripANSI(output))
	if out == "" || len(out) > cliOwnErrorMax {
		return false
	}
	return detectProviderAuthFailure(provider, out)
}

// statusConfirmedAuthFailure is for a pane that still runs: its text alone
// never marks a provider, so only the provider CLI's own status check (codex)
// can confirm it.
func statusConfirmedAuthFailure(ctx context.Context, provider, binary string, env []string, text string) bool {
	if canonicalAuthProvider(provider) != "codex" {
		return false
	}
	if detected, _ := providerAuthFailureEvidence(provider, text); !detected {
		return false
	}
	return errors.Is(defaultAuthPreflight(ctx, provider, binary, env), ErrProviderNotSignedIn)
}

// providerAnswered is a successful launch or answer from provider: it clears
// a signed-out mark without a restart. It acts only when a mark exists.
func (w *Workspace) providerAnswered(provider string) {
	if w == nil {
		return
	}
	name := firstNonEmpty(canonicalNeutralProvider(provider), providerWorker(provider), strings.TrimSpace(provider))
	if name == "" {
		return
	}
	marked := false
	s := &w.v2m
	s.mu.Lock()
	if _, ok := s.signedOut[authProviderKey(name)]; ok {
		delete(s.signedOut, authProviderKey(name))
		marked = true
	}
	s.mu.Unlock()
	if w.clearProviderAuthUnavailable(provider) {
		marked = true
	}
	if !marked {
		return
	}
	w.mu.RLock()
	rt := w.runtime
	w.mu.RUnlock()
	rt.NoteProviderSignedIn(canonicalAuthProvider(provider), "Successful provider launch")
}

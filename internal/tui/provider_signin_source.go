package tui

import (
	"context"
	"errors"
	"strings"
	"time"

	"github.com/Zen1th53/marshal/internal/marshal/driver"
)

// A provider is marked signed out only by its CLI's own failure to start or
// authenticate: its run error (which carries the CLI's own sign-in result), or
// for codex its output confirmed by `codex login status`. What
// a running worker prints or quotes (its reply, its pane, its hand-in
// records) never does. A later successful launch or answer clears the mark.

// cliAuthExitWindow bounds "failure to start or authenticate": a CLI that
// fails to sign in exits soon after it starts; one that ran longer did work.
const cliAuthExitWindow = 2 * time.Minute

// cliOwnErrorMax is the longest output read as a CLI's own error line.
const cliOwnErrorMax = 2048

// cliLaunchAuthFailure reads the finished handle h, the worker CLI's own
// launch. authFailed is how this task's exit is reported: the run error, or a
// short raw error output, names a missing sign-in. providerFailed is the
// stronger claim that may mark the provider signed out: the run error says so
// (it carries the CLI's own sign-in result), or, for codex, the raw output
// says so and `codex login status` confirms it. The detector reads the raw
// output; masking is only for what is stored and shown.
func cliLaunchAuthFailure(ctx context.Context, provider, binary string, env []string, h *driver.Handle) (authFailed, providerFailed bool) {
	if h == nil {
		return false, false
	}
	obs, runErr, done := h.Outcome()
	if !done {
		return false, false
	}
	if runErr != nil && detectProviderAuthFailure(provider, runErr.Error()) {
		return true, true
	}
	raw, _ := h.RawOutput()
	if obs.ExitCode == 0 || !cliOwnErrorLine(provider, raw) {
		return false, false
	}
	if canonicalAuthProvider(provider) == "codex" {
		confirmed := errors.Is(defaultAuthPreflight(ctx, provider, binary, env), ErrProviderNotSignedIn)
		return true, confirmed
	}
	return true, false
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

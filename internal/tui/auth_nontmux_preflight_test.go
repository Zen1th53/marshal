//go:build linux

package tui

import (
	"context"
	"io"
	"strings"
	"testing"
)

// TestAuthPreflightNonTmuxBlocksLaunch proves the direct TTY takeover path runs
// the provider-auth preflight before surrendering the terminal and refuses an
// unsigned-in provider before its binary is launched.
func TestAuthPreflightNonTmuxBlocksLaunch(t *testing.T) {
	sweepWorkEnvironment(t)
	installDialectDoubles(t)
	_, ws, ctx := acceptanceWorkspace(t)
	ws.terminal = &Terminal{isTerm: true, out: io.Discard, inFd: -1, outFd: -1}
	withChatHost(t, ws)

	t.Cleanup(SetAuthPreflightForTest(func(ctx context.Context, provider, binary string, env []string) error {
		if canonicalAuthProvider(provider) == "codex" {
			return ErrProviderNotSignedIn
		}
		return nil
	}))

	_, err := ws.runNativeAgent(ctx, "codex", nil)
	if err == nil || !strings.Contains(err.Error(), "Codex is not signed in; /codex login") {
		t.Fatalf("expected non-tmux launch to refuse with auth error, got %v", err)
	}

	p, ok := authNontmuxParticipant(ws, "codex")
	if !ok {
		t.Fatal("codex participant missing after preflight refusal")
	}
	if p.IsActive || p.Model != UnavailableModel {
		t.Fatalf("expected codex UNAVAILABLE after preflight refusal, got IsActive=%v Model=%q", p.IsActive, p.Model)
	}
}

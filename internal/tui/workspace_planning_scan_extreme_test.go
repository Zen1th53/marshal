//go:build !governed

package tui

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/Zen1th53/marshal/internal/app"
	"github.com/Zen1th53/marshal/internal/statepath"
)

func TestWorkspacePlanningReadKeepsKeysResponsiveAndCancelsOnQuit(t *testing.T) {
	w := emptyBoardWorkspace(t)
	t.Cleanup(w.Close)
	started := make(chan struct{})
	finished := make(chan error, 1)
	release := make(chan struct{})
	defer close(release)
	lease := &proposalMCPLease{}
	w.startBackground(t.Context(), func(ctx context.Context) {
		w.proposalMCP.mu.Lock()
		defer w.proposalMCP.mu.Unlock()
		_, err := w.readPlanningWithoutLeaseLock(ctx, lease, func(ctx context.Context, _ app.MCPLaunch, _ string, _ **nativePlanningLeaseRead) (json.RawMessage, error) {
			close(started)
			select {
			case <-ctx.Done():
				return nil, ctx.Err()
			case <-release:
				return nil, errors.New("test released the scan")
			}
		})
		finished <- err
	})
	select {
	case <-started:
	case <-time.After(2 * time.Second):
		t.Fatal("planning read did not start")
	}

	handled := make(chan bool, 1)
	go func() {
		// A Board repaint must also be able to take the live lease lock.
		w.proposalMCP.mu.Lock()
		w.proposalMCP.mu.Unlock()
		// Since v0.9.4 the MCP failure is the Ctrl+K action fkey.mcp (F6
		// left the Board), and q asks before a settled Enter leaves.
		w.runBoardAction(t.Context(), "fkey.mcp")
		w.handleTerminalKey(t.Context(), runeKey('q'))
		if kind, _ := w.quitAsking(); kind == quitAskNone {
			handled <- w.commandExitRequested()
			return
		}
		w.handleTerminalKey(t.Context(), KeyEvent{Type: KeyEnter, At: w.quitArm.at.Add(keySettle + confirmPause)})
		handled <- w.commandExitRequested()
	}()
	select {
	case exited := <-handled:
		if !exited || !strings.Contains(w.state.LastOutput, mcpNoFailure) {
			t.Fatalf("quit = %t, MCP action output = %q", exited, w.state.LastOutput)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("Board input blocked on the planning read")
	}

	w.Close()
	select {
	case err := <-finished:
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("planning read returned %v", err)
		}
	default:
		t.Fatal("workspace closed before the planning read stopped")
	}
}

func TestWorkspaceCloseDuringMCPLaunchDoesNotRecordFailure(t *testing.T) {
	w := emptyBoardWorkspace(t)
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	for _, err := range []error{
		w.marshalMCPLaunchFailed(ctx, "codex", errors.New("launch stopped")),
		w.marshalMCPLaunchFailed(t.Context(), "codex", errProposalWorkspaceClosed),
	} {
		if !errors.Is(err, context.Canceled) || w.reportMarshalStartFailure(err) || w.mcpFailed() {
			t.Fatalf("shutdown recorded an actionable MCP failure: %v", err)
		}
		w.recordCommandResult("/marshal chat", "", err)
	}
	if _, err := os.Stat(statepath.Path(w.workDir, tuiErrorLog...)); !os.IsNotExist(err) {
		t.Fatalf("shutdown wrote a launch error: %v", err)
	}
}

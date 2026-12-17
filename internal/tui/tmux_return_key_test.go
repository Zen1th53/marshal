//go:build linux

package tui

import (
	"context"
	"github.com/Zen1th53/marshal/internal/statepath"
	"os"
	"strings"
	"testing"

	"github.com/Zen1th53/marshal/internal/tmux"
)

func TestTmuxF11SelectsControlAndForwardsReturnKey(t *testing.T) {
	fakeProviderCLIs(t, "codex", "claude", "opencode", "agy")
	fake, log := setupFakeTmux(t)
	w := NewWorkspace(nil, "project", "session")
	defer w.Close()
	w.tmuxPath, w.tmuxSession, w.tmuxMarshalPaneID = fake, "test-session", "%0"
	w.workDir = t.TempDir()
	for _, pane := range []string{"%0", "%1", "%2"} {
		if err := w.bindWorkspaceKeys(context.Background(), pane, w.workDir); err != nil {
			t.Fatal(err)
		}
	}
	data, err := os.ReadFile(log)
	if err != nil {
		t.Fatal(err)
	}
	// Since v0.9.4 the control pane has its own -board table: its F11 goes
	// to the Board itself (no window jump that would bypass Home's input
	// routing); the chat and worker panes select the control window first.
	table := statepath.Name + "-keys-" + tmux.ProjectHash(w.workDir)
	bindings, board := 0, 0
	for _, line := range strings.Split(string(data), "\n") {
		switch {
		case strings.HasPrefix(line, "bind-key -T "+table+" F11 "):
			bindings++
			if !strings.Contains(line, "select-window -t test-session:@0 ; send-keys -t %0 F11") {
				t.Fatalf("tmux F11 fails to notify the control centre: %s", line)
			}
		case strings.HasPrefix(line, "bind-key -T "+table+"-board F11 "):
			board++
			if !strings.Contains(line, "send-keys -t %0 F11") || strings.Contains(line, "select-window") {
				t.Fatalf("the control pane's F11 leaves the Board: %s", line)
			}
		}
	}
	if bindings != 2 || board != 1 {
		t.Fatalf("expected return bindings for chat and worker and the Board's own F11; got %d and %d", bindings, board)
	}
}

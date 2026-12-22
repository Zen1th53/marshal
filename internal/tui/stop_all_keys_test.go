//go:build linux

package tui

import (
	"context"
	"os"
	"strings"
	"testing"
)

func TestStopAllKeyStaysWithEveryPane(t *testing.T) {
	fake, log := setupFakeTmux(t)
	w := NewWorkspace(nil, "project", "session")
	w.tmuxPath = fake
	w.workDir = t.TempDir()
	w.tmuxSession = fixtureTmuxNamespace(t, w.providerRoot())
	t.Setenv("MARSHAL_TEST_FORCE_TMUX", "1")
	// Use real tmux ID syntax: Marshal %0, its chat %1, and a worker %2.
	w.tmuxMarshalPaneID = "%0"
	for _, pane := range []string{"%0", "%1", "%2"} {
		if err := w.bindWorkspaceKeys(context.Background(), pane, w.workDir); err != nil {
			t.Fatal(err)
		}
	}
	data, err := os.ReadFile(log)
	if err != nil {
		t.Fatal(err)
	}
	// Ctrl+X and Alt+X stay with the pane they are typed in (OpenCode's
	// leader key is Ctrl+X); each table unbinds what earlier builds bound.
	if strings.Contains(string(data), "C-x if-shell") || strings.Contains(string(data), "send-keys -t %0 C-x") || strings.Count(string(data), " C-x\n") != 3 {
		t.Fatalf("a pane still forwards the stop key: %s", data)
	}
	if strings.Contains(string(data), "/stop all") {
		t.Fatal("stop key typed into a composer")
	}
}

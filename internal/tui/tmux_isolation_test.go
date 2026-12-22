//go:build linux

package tui

import (
	"context"
	"os"
	"testing"
)

func TestStatusProjectionDoesNotInitializeChat(t *testing.T) {
	_, log := setupFakeTmux(t)
	w := NewWorkspace(nil, "project", "session")
	w.workDir = t.TempDir()
	w.updateTmuxStatusLine(context.Background())
	if len(w.tmuxActiveWins) != 0 {
		t.Fatal("status projection started an unowned monitor")
	}
	data, err := os.ReadFile(log)
	if err != nil && !os.IsNotExist(err) {
		t.Fatal(err)
	}
	if len(data) != 0 {
		t.Fatalf("status projection initialized tmux: %s", data)
	}
}

func TestInactiveTmuxDoesNotInitializeChat(t *testing.T) {
	_, log := setupFakeTmux(t)
	t.Setenv("TMUX", "")
	t.Setenv("MARSHAL_TEST_FORCE_TMUX", "")
	w := NewWorkspace(nil, "project", "session")
	w.workDir = t.TempDir()
	cleanupTmuxWorkspace(t, w)
	if w.isTmuxActive() {
		t.Fatal("reported an active tmux connection outside tmux")
	}
	w.tmuxMu.Lock()
	agents := len(w.tmuxActiveWins)
	w.tmuxMu.Unlock()
	data, err := os.ReadFile(log)
	if err != nil && !os.IsNotExist(err) {
		t.Fatal(err)
	}
	if agents != 0 || len(data) != 0 {
		t.Fatalf("inactive check initialized tmux: agents=%d commands=%s", agents, data)
	}
}

//go:build linux

package tui

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/Zen1th53/marshal/internal/statepath"
	"github.com/Zen1th53/marshal/internal/tmux"
)

// Sessions the owner opens still have a window of their own. Workers have
// none; their tests are in worker_transport_test.go.

func realTmuxWorkspace(t *testing.T, projectRoot ...string) *Workspace {
	t.Helper()
	bin, err := exec.LookPath("tmux")
	if err != nil {
		t.Fatal(err)
	}
	sockDir, err := os.MkdirTemp("/tmp", "tmx-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(sockDir) })
	sock := filepath.Join(sockDir, "tmux.sock")
	wrapper := filepath.Join(t.TempDir(), "tmux")
	if err := os.WriteFile(wrapper, []byte("#!/bin/sh\nexec "+bin+" -S "+sock+" \"$@\"\n"), 0700); err != nil {
		t.Fatal(err)
	}
	tmux.SetBinaryPath(wrapper)
	// Keep every tmux artifact (socket, lock files, server working state) in
	// the test's private directory so no test shares a server with another.
	t.Setenv("TMUX_TMPDIR", sockDir)
	t.Cleanup(func() {
		exec.Command(bin, "-S", sock, "kill-server").Run()
		tmux.ResetBinaryPath()
	})
	ctx := context.Background()
	w := NewWorkspace(nil, "project", "session")
	w.workDir = t.TempDir()
	if len(projectRoot) != 0 {
		w.workDir = projectRoot[0]
	}
	session := tmux.SessionName(w.workDir)
	if _, err := tmux.RunCommand(ctx, "new-session", "-d", "-s", session, "-n", statepath.Name, "sleep", "600"); err != nil {
		t.Fatal(err)
	}
	cleanupTmuxWorkspace(t, w)
	w.tmuxPath = wrapper
	w.tmuxSession = session
	w.tmuxMarshalWin = session + ":" + statepath.Name
	t.Setenv("TMUX", sock+",1,0")
	t.Setenv("MARSHAL_TEST_FORCE_TMUX", "1")
	for _, args := range [][]string{{"init", "-q"}, {"-c", "user.name=test", "-c", "user.email=test@example.com", "commit", "--allow-empty", "-qm", "base"}} {
		c := exec.Command("git", args...)
		c.Dir = w.workDir
		if out, err := c.CombinedOutput(); err != nil {
			t.Fatalf("%s %v", out, err)
		}
	}
	if err := os.WriteFile(filepath.Join(w.workDir, ".git", "info", "exclude"), []byte(statepath.DirName+"/\n"), 0600); err != nil {
		t.Fatal(err)
	}
	return w
}

// Launch returns before a worker necessarily produces output. Evidence tests
// must observe the fixture's output before asking StopAll to cancel it.
func waitForTmuxOutput(t *testing.T, pane, want string) {
	t.Helper()
	deadline := time.Now().Add(ptyWait(3 * time.Second))
	var out string
	for {
		// Each capture has its own bound: a capture cut off by the wait's
		// deadline failed with "signal: killed" and hid the pane's text.
		ctx, cancel := context.WithTimeout(context.Background(), ptyWait(2*time.Second))
		captured, err := tmux.CapturePane(ctx, pane)
		cancel()
		if err == nil {
			out = captured
			if strings.Contains(out, want) {
				return
			}
		}
		if time.Now().After(deadline) {
			if err != nil {
				t.Fatalf("pane %s missing %q (last capture: %v); last text: %q", pane, want, err, out)
			}
			t.Fatalf("pane %s missing %q: %q", pane, want, out)
		}
		time.Sleep(10 * time.Millisecond)
	}
}

// waitForTmuxOutputAbsent polls until the pane no longer contains want.
func waitForTmuxOutputAbsent(t *testing.T, pane, want string) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), ptyWait(3*time.Second))
	defer cancel()
	ticker := time.NewTicker(10 * time.Millisecond)
	defer ticker.Stop()
	for {
		out, err := tmux.CapturePane(ctx, pane)
		if err != nil {
			t.Fatalf("capture %s waiting for %q to disappear: %v", pane, want, err)
		}
		if !strings.Contains(out, want) {
			return
		}
		select {
		case <-ctx.Done():
			t.Fatalf("pane %s still contains %q: %q", pane, want, out)
		case <-ticker.C:
		}
	}
}

func assertNativePaneInput(t *testing.T, ctx context.Context, pane, want string) {
	t.Helper()
	out, err := tmux.RunCommand(ctx, "display-message", "-p", "-t", pane, "#{pane_input_off}")
	if err != nil || strings.TrimSpace(string(out)) != want {
		t.Fatalf("pane_input_off = %q, want %s: %v", out, want, err)
	}
}

// tableKeyBinding returns the binding of one key in one table. tmux 3.7
// prints nothing for "list-keys -T table key", so the full listing is
// filtered instead.
func tableKeyBinding(ctx context.Context, table, key string) ([]byte, error) {
	out, err := tmux.RunCommand(ctx, "list-keys")
	if err != nil {
		return nil, err
	}
	var lines []string
	for _, line := range strings.Split(string(out), "\n") {
		f := strings.Fields(line)
		if len(f) >= 4 && f[1] == "-T" && f[2] == table && f[3] == key {
			lines = append(lines, line)
		}
	}
	return []byte(strings.Join(lines, "\n")), nil
}

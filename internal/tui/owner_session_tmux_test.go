//go:build linux

package tui

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/Zen1th53/marshal/internal/statepath"
	"github.com/Zen1th53/marshal/internal/testutil/processcheck"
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

func TestInteractiveTmuxNormalCompletionReapsDescendants(t *testing.T) {
	w := realTmuxWorkspace(t)
	index := 0
	processcheck.CompletionWithin(t, 5*time.Second, func(script string) error {
		_, err := w.runNativeAgentInTmux(context.Background(), nativeLaunchOperator, fmt.Sprintf("test-%d", index), "Test", w.workDir, "/bin/sh", []string{"-c", script}, nil, nil, nil, nil, nil, nil, nil)
		if err != nil {
			return err
		}
		w.tmuxMu.Lock()
		a := w.tmuxActiveWins[fmt.Sprintf("test-%d", index)]
		index++
		w.tmuxMu.Unlock()
		if a == nil || a.handle == nil {
			return fmt.Errorf("interactive window has no driver lifecycle handle")
		}
		select {
		case <-a.handle.Done():
		case <-time.After(time.Second):
			return fmt.Errorf("worker did not complete")
		}
		return nil
	})
}

func TestProviderCleanupResetsShortcutBeforeRemoval(t *testing.T) {
	for _, entry := range []struct {
		name, id, provider string
		reset, fail        bool
	}{
		{"codex", "codex", "codex", true, false},
		{"claude", "claude", "claude", true, false},
		{"opencode", "opencode", "opencode", true, false},
		{"agy", "agy", "agy", true, false},
		{"reset failure", "opencode", "opencode", true, true},
		{"task", "task-a", "opencode", false, false},
		{"chat", "marshal-chat", "opencode", false, false},
	} {
		t.Run(entry.name, func(t *testing.T) {
			binary, log := setupFakeTmux(t)
			if entry.fail {
				script, err := os.ReadFile(binary)
				if err != nil {
					t.Fatal(err)
				}
				script = []byte(strings.Replace(string(script), `case "$1" in`, "case \"$1\" in\n  bind-key) exit 1 ;;", 1))
				if err := os.WriteFile(binary, script, 0700); err != nil {
					t.Fatal(err)
				}
			}
			w := NewWorkspace(nil, "project", "session")
			root := t.TempDir()
			w.workDir = root
			w.tmuxSession = fixtureTmuxNamespace(t, root)
			a := &activeTmuxAgent{id: entry.id, provider: entry.provider, paneID: "%129", windowID: "@129"}
			w.tmuxActiveWins[a.id] = a
			err := w.retainAndCloseAgent(t.Context(), a, root, "completed")
			if (err != nil) != entry.fail {
				t.Fatalf("cleanup error = %v, expected failure %v", err, entry.fail)
			}
			data, err := os.ReadFile(log)
			if err != nil {
				t.Fatal(err)
			}
			calls := string(data)
			binding, removal := strings.Index(calls, "bind-key -T"), strings.Index(calls, "kill-pane")
			if (binding >= 0) != entry.reset {
				t.Fatalf("shortcut reset = %v, want %v: %s", binding >= 0, entry.reset, calls)
			}
			if entry.reset && (!strings.Contains(calls, "send-keys -t ") || !strings.Contains(calls, providerFKey(entry.provider))) {
				t.Fatalf("missing launcher binding: %s", calls)
			}
			for _, call := range strings.Split(calls, "\n") {
				if strings.HasPrefix(call, "bind-key ") && (strings.Contains(call, a.paneID) || strings.Contains(call, a.windowID)) {
					t.Fatalf("replacement shortcut targets removed provider: %s", call)
				}
			}
			if entry.fail {
				if removal >= 0 || a.cleaned || w.tmuxActiveWins[a.id] == nil {
					t.Fatalf("removed provider after failed shortcut reset: %s", calls)
				}
			} else if removal < 0 || (entry.reset && binding > removal) || !a.cleaned || w.tmuxActiveWins[a.id] != nil {
				t.Fatalf("cleanup did not reset before removal: %s", calls)
			}
		})
	}
}

func TestProviderKeyAfterWindowClosesHasNoDeadTarget(t *testing.T) {
	for _, provider := range []string{"codex", "claude", "opencode", "agy"} {
		t.Run(provider, func(t *testing.T) {
			w := realTmuxWorkspace(t)
			ctx := t.Context()
			if err := tmux.NewWindow(ctx, w.tmuxSession, provider, w.workDir, nil, []string{"sleep", "600"}); err != nil {
				t.Fatal(err)
			}
			panes, err := tmux.ListPanes(ctx, w.tmuxSession)
			if err != nil {
				t.Fatal(err)
			}
			var a *activeTmuxAgent
			for _, pane := range panes {
				if pane.WindowName == provider {
					a = &activeTmuxAgent{id: provider, provider: provider, label: provider, role: "worker", paneID: pane.PaneID, windowID: pane.WindowID, window: provider}
				}
			}
			if a == nil {
				t.Fatal("provider pane absent")
			}
			w.tmuxActiveWins[a.id] = a
			table, key := statepath.Name+"-keys-"+tmux.ProjectHash(w.workDir), providerFKey(provider)
			if err := tmux.BindWindowKey(ctx, a.paneID, table, key, "select-window", "-t", a.paneID); err != nil {
				t.Fatal(err)
			}
			before, err := tableKeyBinding(ctx, table, key)
			if err != nil || !strings.Contains(string(before), w.tmuxSession+":"+a.windowID) {
				t.Fatalf("initial binding: %s %v", before, err)
			}
			if err := w.retainAndCloseAgent(ctx, a, w.workDir, "completed"); err != nil {
				t.Fatal(err)
			}
			after, err := tableKeyBinding(ctx, table, key)
			if err != nil {
				t.Fatal(err)
			}
			if strings.Contains(string(after), a.windowID) || strings.Contains(string(after), a.paneID) {
				t.Fatalf("binding targets removed provider: %s", after)
			}
			if !strings.Contains(string(after), "send-keys -t ") || !strings.Contains(string(after), key) {
				t.Fatalf("operator cannot reopen through the launcher: %s", after)
			}
			panes, err = tmux.ListPanes(ctx, w.tmuxSession)
			if err != nil {
				t.Fatal(err)
			}
			for _, pane := range panes {
				if pane.PaneID == a.paneID {
					t.Fatal("provider pane was not removed")
				}
			}
		})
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

func TestNativeHostOptionFailuresAbortLaunch(t *testing.T) {
	for _, option := range []string{"remain-on-exit", "select-pane"} {
		t.Run(option, func(t *testing.T) {
			bin, log, _ := setupFakeTmuxWithDeadFile(t)
			original := bin + "-original"
			if err := os.Rename(bin, original); err != nil {
				t.Fatal(err)
			}
			script := "#!/bin/sh\ncase \"$1\" in set-option|select-pane) case \"$*\" in *" + option + "*) exit 1;; esac;; esac\nexec " + original + " \"$@\"\n"
			if err := os.WriteFile(bin, []byte(script), 0700); err != nil {
				t.Fatal(err)
			}
			w := NewWorkspace(nil, "project", "session")
			w.workDir = t.TempDir()
			w.tmuxSession = fixtureTmuxNamespace(t, w.providerRoot())
			w.tmuxPath = bin
			if _, err := w.runNativeAgentInTmux(context.Background(), nativeLaunchOperator, "test", "Test", w.workDir, "/bin/sh", []string{"-c", "touch worker-started; sleep 30"}, nil, nil, nil, nil, nil, nil, nil); err == nil {
				t.Fatal("host option failure was ignored")
			} else {
				t.Logf("host rejection: %v", err)
			}
			if len(w.tmuxActiveWins) != 0 {
				t.Fatal("failed host was registered")
			}
			if _, err := os.Stat(filepath.Join(w.workDir, "worker-started")); !os.IsNotExist(err) {
				t.Fatalf("worker started despite failed host: %v", err)
			}
			data, err := os.ReadFile(log)
			if err != nil || !strings.Contains(string(data), "kill-pane") {
				t.Fatalf("failed host was not removed: %s %v", data, err)
			}
		})
	}
}

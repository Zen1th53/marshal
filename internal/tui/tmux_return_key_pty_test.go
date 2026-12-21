//go:build linux

package tui

import (
	"context"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/Zen1th53/marshal/internal/tmux"
)

func TestRealClientF11ClosesControlCentreOverlays(t *testing.T) {
	t.Setenv("MARSHAL_NO_UPDATE_CHECK", "1")
	fakeProviderCLIs(t, "codex", "claude", "opencode", "agy")
	w := realTmuxWorkspace(t)
	bin := buildMarshalBinary(t)
	project := initProject(t, bin)
	// A saved default provider names the planner, but these fake CLIs pass
	// no planner check, so the launch screen still opens once the launch
	// check has decided (passLaunchScreen below).
	if err := saveDefaultProvider(project, "codex"); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", filepath.Dir(w.tmuxPath)+string(os.PathListSeparator)+os.Getenv("PATH"))
	ctx := context.Background()
	panes, err := tmux.ListPanes(ctx, w.tmuxSession)
	if err != nil || len(panes) != 1 {
		t.Fatalf("control pane: %+v %v", panes, err)
	}
	pane := panes[0].PaneID
	w.tmuxMarshalPaneID = pane
	if _, err := tmux.RunCommand(ctx, "respawn-pane", "-k", "-t", pane, "-c", project, bin, "tui"); err != nil {
		t.Fatal(err)
	}
	// The Marshal in the pane keeps writing under the project folder; stop
	// it and wait for it to exit before the project's TempDir is removed
	// (cleanups run last-registered first).
	if out, err := tmux.RunCommand(ctx, "display-message", "-p", "-t", pane, "#{pane_pid}"); err == nil {
		if pid, convErr := strconv.Atoi(strings.TrimSpace(string(out))); convErr == nil && pid > 0 {
			t.Cleanup(func() {
				_ = syscall.Kill(pid, syscall.SIGTERM)
				for deadline := time.Now().Add(5 * time.Second); time.Now().Before(deadline); time.Sleep(50 * time.Millisecond) {
					if syscall.Kill(pid, 0) != nil {
						return
					}
				}
				_ = syscall.Kill(pid, syscall.SIGKILL)
				time.Sleep(200 * time.Millisecond)
			})
		}
	}
	master, slave := openPTY(t)
	setWinsize(slave, 30, 120)
	client := exec.Command(w.tmuxPath, "attach-session", "-t", w.tmuxSession)
	client.Stdin, client.Stdout, client.Stderr = slave, slave, slave
	client.Env = append(os.Environ(), "TERM=xterm-256color")
	client.SysProcAttr = &syscall.SysProcAttr{Setsid: true, Setctty: true, Ctty: 0}
	if err := client.Start(); err != nil {
		t.Fatal(err)
	}
	defer func() { _ = client.Process.Kill(); _ = client.Wait() }()
	go io.Copy(io.Discard, master)
	clientState := func(ctx context.Context, t *testing.T) string {
		t.Helper()
		out, err := tmux.RunCommand(ctx, "list-clients", "-t", w.tmuxSession, "-F", "#{client_pid} #{pane_id} #{client_key_table}")
		if err != nil {
			t.Fatalf("query attached client: %v", err)
		}
		// A second client can observe the same session. Only the client
		// attached to this PTY receives the F11 we write below.
		for _, line := range strings.Split(string(out), "\n") {
			if state, ok := strings.CutPrefix(line, strconv.Itoa(client.Process.Pid)+" "); ok {
				return state
			}
		}
		return "PTY client missing: " + string(out)
	}
	boardFrame := func(out string) bool {
		return (strings.Contains(out, "MARSHAL") || strings.Contains(out, "Marshal")) &&
			// v0.9.3 ("A calmer Home"): Home has no Web row any more.
			strings.Contains(out, "From you  ") && strings.Contains(out, "Now  ") &&
			// The launch screen (v0.9.2: no "Who plans?" any more).
			!strings.Contains(out, "No provider can plan yet.")
	}
	waitForBoard := func(t *testing.T, stage string) {
		t.Helper()
		waitForF11Condition(t, stage, func(ctx context.Context) (bool, string) {
			active := clientState(ctx, t)
			out, err := tmux.CapturePane(ctx, pane)
			if err != nil {
				t.Fatalf("capture control pane: %v", err)
			}
			selected, _, _ := strings.Cut(active, " ")
			// These fake CLIs cannot start a Marshal chat, so F11 may answer
			// with why in a box over the Board; the owner closes it with Esc.
			// That box is not one of the overlays under test.
			if strings.Contains(out, "─ ANSWER ") && strings.Contains(out, "could not start") {
				_, _ = tmux.RunCommand(ctx, "send-keys", "-t", pane, "Escape")
				return false, "client=" + active + "\n" + out
			}
			// The header can survive a redraw of an overlay. Require the
			// Board rows and both overlay titles to agree in one capture.
			return selected == pane && boardFrame(out) &&
					!strings.Contains(out, "Git Diff") && !strings.Contains(out, " ACTIONS "),
				"client=" + active + "\n" + out
		})
	}
	waitForBoard(t, "client attached to the home Board")
	// The launch screen "No provider can plan yet." (v0.9.2: Marshal picks
	// the planner itself) can open after Home was painted, and it takes the
	// keys. Answer it as the owner does: Enter goes on to the Board.
	passLaunchScreen := func(t *testing.T, wait time.Duration) {
		t.Helper()
		deadline := time.Now().Add(ptyWait(wait))
		for {
			ctx, cancel := context.WithTimeout(context.Background(), ptyWait(2*time.Second))
			out, err := tmux.CapturePane(ctx, pane)
			cancel()
			if err == nil && strings.Contains(out, "No provider can plan yet.") {
				if _, err := master.Write([]byte("\r")); err != nil {
					t.Fatal(err)
				}
				waitForBoard(t, "Enter went on from the launch screen to the Board")
				return
			}
			if time.Now().After(deadline) {
				return
			}
			time.Sleep(50 * time.Millisecond)
		}
	}
	passLaunchScreen(t, 10*time.Second)
	var workerPane string
	if err := tmux.NewWindow(ctx, w.tmuxSession, "worker", project, nil, []string{"sleep", "600"}, &workerPane); err != nil {
		t.Fatal(err)
	}
	if err := w.bindWorkspaceKeys(ctx, workerPane, project); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		name    string
		diff    bool
		palette bool
		worker  bool
	}{
		{name: "diff/control", diff: true},
		{name: "palette/control", palette: true},
		{name: "diff/worker", diff: true, worker: true},
		{name: "palette/worker", palette: true, worker: true},
		{name: "diff-and-palette/control", diff: true, palette: true},
		{name: "diff-and-palette/worker", diff: true, palette: true, worker: true},
	} {
		if !t.Run(tc.name, func(t *testing.T) {
			if err := tmux.SelectWindow(ctx, pane); err != nil {
				t.Fatal(err)
			}
			passLaunchScreen(t, 0)
			if tc.diff {
				// F3 left the Board in v0.9.4 ("One screen, few keys");
				// the diff opens from the command line.
				if _, err := master.Write([]byte("/diff\r")); err != nil {
					t.Fatal(err)
				}
				waitForTmuxOutput(t, pane, "Git Diff")
			}
			if tc.palette {
				// The diff owns the screen even with a palette open behind it.
				// Observe the palette independently in the palette-only cases.
				if tc.diff {
					// Enqueue directly in the control pane before switching windows:
					// the hidden palette cannot acknowledge attached-client input
					// with a visible frame, unlike the palette-only cases below.
					if _, err := tmux.RunCommand(ctx, "send-keys", "-t", pane, "C-k"); err != nil {
						t.Fatal(err)
					}
				} else {
					if _, err := master.Write([]byte("\x0b")); err != nil {
						t.Fatal(err)
					}
					waitForTmuxOutput(t, pane, " ACTIONS ")
				}
			}
			if tc.worker {
				if err := tmux.SelectWindow(ctx, workerPane); err != nil {
					t.Fatal(err)
				}
				// Window selection and the hook that activates the worker
				// key table must both reach the client before it reads F11.
				want := workerPane + " " + workspaceKeyTable(project)
				waitForF11Condition(t, "worker key table active", func(ctx context.Context) (bool, string) {
					active := clientState(ctx, t)
					return active == want, active
				})
			}
			if _, err := master.Write([]byte("\x1b[23~")); err != nil {
				t.Fatal(err)
			}
			waitForBoard(t, "F11 returned to the control centre with both overlays closed")
		}) {
			return
		}
	}
}

func waitForF11Condition(t *testing.T, want string, observe func(context.Context) (bool, string)) {
	t.Helper()
	deadline := time.Now().Add(ptyWait(3 * time.Second))
	for {
		// Each look has its own bound: a tmux query cut off by the wait's
		// deadline failed with "signal: killed" and hid the state.
		ctx, cancel := context.WithTimeout(context.Background(), ptyWait(2*time.Second))
		ready, state := observe(ctx)
		cancel()
		if ready {
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("timed out waiting for %s\n%s", want, state)
		}
		time.Sleep(10 * time.Millisecond)
	}
}

//go:build linux

package tui

import (
	"context"
	"fmt"
	"github.com/Zen1th53/marshal/internal/statepath"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Zen1th53/marshal/internal/marshal"
	"github.com/Zen1th53/marshal/internal/marshal/driver"
	"github.com/Zen1th53/marshal/internal/tmux"
)

func setupFakeTmuxWithDeadFile(t *testing.T) (fakeTmuxPath, logFile, deadFile string) {
	t.Helper()
	tempDir := t.TempDir()
	logFile = filepath.Join(tempDir, "tmux_argv.log")
	winFile := filepath.Join(tempDir, "tmux_windows.log")
	deadFile = filepath.Join(tempDir, "tmux_dead.flag")
	fakeTmuxPath = filepath.Join(tempDir, "tmux")

	script := fmt.Sprintf(`#!/bin/sh
echo "$@" >> %q
winFile=%q
deadFile=%q
session="${MARSHAL_FAKE_TMUX_SESSION:-test-session}"
control="${MARSHAL_FAKE_TMUX_CONTROL:-marshal}"
composer="$winFile.composer"
case "$1" in
  new-window)
    prev=""
    for a in "$@"; do
      if [ "$prev" = "-n" ]; then
        echo "$a" >> "$winFile"
        case " $* " in
          *" -d "*) ;;
          *) printf '%%s\n' "$a" > "$winFile.selected" ;;
        esac
      fi
      prev="$a"
    done
    case " $* " in *" -P "*) printf '%%%%%%s\n' "$(wc -l < "$winFile")" ;; esac
    exit 0
    ;;
  select-window)
    printf '%%s\n' "$3" > "$winFile.selected"
    exit 0
    ;;
  kill-pane)
    target="$3"
    case "$target" in
      %%*)
        paneIndex="${target#%%}"
        awk -v paneIndex="$paneIndex" 'NR == paneIndex { print ""; next } { print }' "$winFile" > "$winFile.tmp"
        mv "$winFile.tmp" "$winFile"
        ;;
    esac
    exit 0
    ;;
  respawn-window|respawn-pane)
    exit 0
    ;;
  display-message)
    case "$*" in
      *"#{pane_id} #{pane_in_mode} #{pane_dead}"*)
        target="$4"
        dead=0
        if [ -f "$deadFile" ]; then dead=1; fi
        printf '%%s 0 %%s\n' "$target" "$dead"
        exit 0
        ;;
      *"#{pane_height} #{pane_width}"*) printf '40 120\n'; exit 0;;
      *"#{session_id}"*)
        printf '$0\n'
        exit 0
        ;;
      *"#{session_name}:#{window_id}"*)
        target=""
        prev=""
        for a in "$@"; do
          if [ "$prev" = "-t" ]; then target="$a"; fi
          prev="$a"
        done
        case "$target" in
          %%*) printf '%%s:@%%s\n' "$session" "${target#%%}" ;;
          *) printf '%%s:@0\n' "$session" ;;
        esac
        exit 0
        ;;
      *"#{session_name}"*"#{window_name}"*"#{window_id}"*)
        printf '%%s\t%%s\t@0\n' "$session" "$control"
        exit 0
        ;;
      *"#{session_name}"*)
        printf '%%s\n' "$session"
        exit 0
        ;;
      *"#{pane_id}"*)
        # A targeted query must resolve that pane, not default to Marshal.
        target=""
        prev=""
        for a in "$@"; do
          if [ "$prev" = "-t" ]; then target="$a"; fi
          prev="$a"
        done
        case "$target" in
          "") printf '%%%%0\n'; exit 0 ;;
          %%) exit 1 ;;
          %%*[!0-9]*) exit 1 ;;
          %%*) printf '%%s\n' "$target"; exit 0 ;;
          "$control"|*:"$control") printf '%%%%0\n'; exit 0 ;;
        esac
        if [ -f "$winFile" ]; then
          idx=1
          while read -r w; do
            if [ "$target" = "$w" ] || [ "${target#*:}" = "$w" ]; then
              printf '%%%%%%s\n' "$idx"
              exit 0
            fi
            idx=$((idx + 1))
          done < "$winFile"
        fi
        exit 1
        ;;
      *"#{pane_pid}"*)
        # The PID list-panes reports for the same pane (%%0 is 100, %%N is
        # 100+N), as a real server answers: an agent record keeps the pane's
        # PID, and reattaching adopts only a pane whose PID still matches.
        target=""
        prev=""
        for a in "$@"; do
          if [ "$prev" = "-t" ]; then target="$a"; fi
          prev="$a"
        done
        case "$target" in
          %%|%%*[!0-9]*) printf '100\n' ;;
          %%*) printf '%%s\n' "$((100 + ${target#%%}))" ;;
          *) printf '100\n' ;;
        esac
        exit 0
        ;;
      *"#{pane_dead}"*)
        if [ -f "$deadFile" ]; then
          printf '1 0\n'
        else
          printf '0 0\n'
        fi
        exit 0
        ;;
    esac
    exit 0
    ;;
  list-panes)
    printf '%%%%0\t@0\t%%s\t100\t0\t0\t0\n' "$control"
    if [ -f "$winFile" ]; then
      idx=1
      while read -r w; do
        if [ -n "$w" ]; then
          printf '%%%%%%s\t@%%s\t%%s\t%%s\t0\t0\t0\n' "$idx" "$idx" "$w" "$((100 + idx))"
        fi
        idx=$((idx + 1))
      done < "$winFile"
    fi
    exit 0
    ;;
  list-windows)
    printf '%%s\n' "$control"
    if [ -f "$winFile" ]; then
      cat "$winFile"
    fi
    exit 0
    ;;
  set-buffer)
    if [ "$MARSHAL_FAKE_TMUX_COMPOSER" = 1 ]; then
      for a in "$@"; do text="$a"; done
      printf '%%s' "$text" > "$composer.buffer"
    fi
    exit 0
    ;;
  paste-buffer)
    if [ "$MARSHAL_FAKE_TMUX_COMPOSER" = 1 ]; then cp "$composer.buffer" "$composer"; fi
    exit 0
    ;;
  send-keys)
    if [ "$MARSHAL_FAKE_TMUX_COMPOSER" = 1 ]; then rm -f "$composer"; fi
    exit 0
    ;;
  capture-pane)
    if [ "$MARSHAL_FAKE_TMUX_COMPOSER" = 1 ]; then
      printf '> '
      if [ -f "$composer" ]; then cat "$composer"; fi
      printf '\n'
      exit 0
    fi
    printf 'Recorded agent output evidence line 1\nRecorded agent output evidence line 2\n'
    exit 0
    ;;
  *)
    exit 0
    ;;
esac
`, logFile, winFile, deadFile)

	if err := os.WriteFile(fakeTmuxPath, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}

	tmux.SetBinaryPath(fakeTmuxPath)
	restoreAuth := SetAuthPreflightForTest(func(context.Context, string, string, []string) error {
		return nil
	})
	t.Cleanup(func() {
		restoreAuth()
		tmux.ResetBinaryPath()
	})
	return fakeTmuxPath, logFile, deadFile
}

func setupFakeTmux(t *testing.T) (fakeTmuxPath, logFile string) {
	fakeTmuxPath, logFile, _ = setupFakeTmuxWithDeadFile(t)
	return fakeTmuxPath, logFile
}

type testMockDriver struct{}

func (m *testMockDriver) Mode() marshal.WorkerMode {
	return marshal.Native
}

func (m *testMockDriver) Launch(ctx context.Context, req driver.Request) (*driver.Handle, error) {
	req.Brief = "task"
	req.Task.BaseCommit = "base"
	n := driver.Native{Binary: "/bin/sh", Args: func(driver.Request) []string { return []string{"-c", "echo test; sleep 30"} }, Parse: func([]byte) []marshal.CommandRecord { return nil }}
	return n.Launch(ctx, req)
}

func (m *testMockDriver) Wait(ctx context.Context, h *driver.Handle) (marshal.HandIn, error) {
	return marshal.HandIn{}, nil
}

func (m *testMockDriver) Cancel(h *driver.Handle) error {
	return (driver.Native{}).Cancel(h)
}

// readyForChatAtLaunch gives w what the Marshal chat's start at launch needs
// today: a project runtime with a checked strong model of provider (v0.9.13;
// "The planner also requires a strong model unless you choose a specific
// one"), the CLI attaches the runtime before InitTmux (cli/tui_cli.go);
// provider as the project's Marshal; and the work mode chosen, since a new
// project's chat waits for that choice (afterWorkModeChoice). w.workDir
// becomes the runtime's project root, so the chat, its window and its records
// share one root. It returns that root.
func readyForChatAtLaunch(t *testing.T, w *Workspace, provider string) string {
	t.Helper()
	stubRoleModels(t, w, provider)
	chooseWorkModeForTest(t, w)
	root := w.providerRoot()
	w.workDir = root
	if err := saveDefaultProvider(root, provider); err != nil {
		t.Fatal(err)
	}
	return root
}

// Monitors must finish before temporary files and the process-global fake tmux
// binary are removed or replaced by the next test's private server.
func cleanupTmuxWorkspace(t *testing.T, w *Workspace) {
	t.Helper()
	t.Cleanup(func() {
		m := w.marshalSession()
		m.mu.Lock()
		cancelDraft, draftDone := m.draftCancel, m.draftDone
		m.mu.Unlock()
		if cancelDraft != nil {
			cancelDraft()
		}
		if draftDone != nil {
			<-draftDone
		}
		w.tmuxMu.Lock()
		agents := make([]*activeTmuxAgent, 0, len(w.tmuxActiveWins))
		for _, a := range w.tmuxActiveWins {
			agents = append(agents, copyAgentLocked(a))
		}
		w.tmuxMu.Unlock()
		for _, a := range agents {
			if a.cancel != nil {
				a.cancel()
			}
			if a.handle != nil && a.driver != nil {
				_ = a.driver.Cancel(a.handle)
			}
		}
		w.tmuxMonitors.Wait()
	})
}

func fixtureTmuxNamespace(t *testing.T, root string) string {
	t.Helper()
	session := "test-session"
	if editionExtreme {
		session = tmux.SessionName(root)
	}
	t.Setenv("MARSHAL_FAKE_TMUX_SESSION", session)
	t.Setenv("MARSHAL_FAKE_TMUX_CONTROL", statepath.Name)
	return session
}

func TestTmuxNotesArePlain(t *testing.T) {
	for _, note := range []struct {
		name string
		text string
	}{
		{"tmuxForeignSessionNote", tmuxForeignSessionNote},
		{"tmuxStateRefusedNote", tmuxStateRefusedNote},
	} {
		for _, banned := range []string{"namespace", "dedicated", "/marshal"} {
			if strings.Contains(note.text, banned) {
				t.Errorf("%s must not contain %q: %q", note.name, banned, note.text)
			}
		}
	}
	if !strings.Contains(tmuxForeignSessionNote, "Ctrl+C") {
		t.Errorf("tmuxForeignSessionNote must mention Ctrl+C: %q", tmuxForeignSessionNote)
	}
}

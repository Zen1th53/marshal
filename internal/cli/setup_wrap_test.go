//go:build linux

package cli

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"golang.org/x/sys/unix"

	"github.com/Zen1th53/marshal/internal/tmux"
	"github.com/Zen1th53/marshal/internal/tui"
)

// terminalLaunch opens Marshal in dir on a terminal cols wide, answers the
// setup question with key and returns what the terminal showed.
func terminalLaunch(t *testing.T, dir, key string, cols uint16) []string {
	t.Helper()
	t.Setenv("TMUX", "")
	t.Setenv(acceptSetupEnv, "")
	t.Setenv("HOME", t.TempDir())
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	t.Setenv("GIT_AUTHOR_NAME", "Marshal Test")
	t.Setenv("GIT_AUTHOR_EMAIL", "test@example.invalid")
	t.Setenv("GIT_COMMITTER_NAME", "Marshal Test")
	t.Setenv("GIT_COMMITTER_EMAIL", "test@example.invalid")
	stubLiveCentre(t)
	t.Setenv("MARSHAL_TEST_FORCE_TMUX_LAUNCH", "1")
	fake := filepath.Join(t.TempDir(), "tmux")
	if err := os.WriteFile(fake, []byte("#!/bin/sh\nexit 1\n"), 0o700); err != nil {
		t.Fatal(err)
	}
	tmux.SetBinaryPath(fake)
	t.Cleanup(tmux.ResetBinaryPath)
	previous := setupConsentInteractive
	setupConsentInteractive = func(*command) bool { return true }
	t.Cleanup(func() { setupConsentInteractive = previous })

	master, slave := setupPTY(t)
	if err := unix.IoctlSetWinsize(int(slave.Fd()), unix.TIOCSWINSZ, &unix.Winsize{Row: 24, Col: cols}); err != nil {
		t.Fatal(err)
	}
	const end = "end of launch"
	read := make(chan string, 1)
	go func() {
		var out strings.Builder
		buf := make([]byte, 4096)
		answered := false
		for !strings.Contains(out.String(), end) {
			n, err := master.Read(buf)
			out.Write(buf[:n])
			if !answered && strings.Contains(out.String(), "[y/N]") {
				answered = true
				_, _ = master.WriteString(key)
			}
			if err != nil {
				break
			}
		}
		read <- out.String()
	}()
	Execute(context.Background(), dir, nil, slave, slave, slave)
	if _, err := slave.WriteString(end + "\n"); err != nil {
		t.Fatal(err)
	}
	select {
	case text := <-read:
		return strings.Split(strings.ReplaceAll(text, "\r\n", "\n"), "\n")
	case <-time.After(10 * time.Second):
		t.Fatal("the terminal printed no end")
		return nil
	}
}

// At the terminal's edge the setup prompt wraps between words, never inside one.
func TestSetupPromptWrapsBetweenWords(t *testing.T) {
	for _, cols := range []uint16{48, 80} {
		for _, key := range []string{"n", "y"} {
			lines := terminalLaunch(t, dirtyGitDirectory(t), key, cols)
			text := strings.Join(lines, "\n")
			for _, line := range lines {
				// The stand-in tmux fails with its own error line.
				if len(line) > int(cols) && !strings.HasPrefix(line, "start tmux session:") {
					t.Errorf("the terminal would break a word at %d columns: %q", cols, line)
				}
			}
			flat := strings.Join(strings.Fields(text), " ")
			want := []string{
				"- commit CAPABILITIES.yaml, PACK-VERSION.yaml and RUNTIME-VERSION.yaml on branch",
				"2 uncommitted files are not included: commit them first if workers should see them.",
				"Set up Marshal here? [y/N]",
			}
			if tui.Edition() == "Marshal" {
				want = append(want, hostWorkersNotice)
			}
			if key == "n" {
				want = append(want, setupDeclinedLine)
			} else {
				want = append(want, "Set up Marshal in this project. Committed CAPABILITIES.yaml")
			}
			for _, sentence := range want {
				if !strings.Contains(flat, sentence) {
					t.Errorf("lost %q at %d columns:\n%s", sentence, cols, text)
				}
			}
			if !strings.Contains(text, "\n    ") {
				t.Errorf("a wrapped point is not indented under its first line:\n%s", text)
			}
		}
	}
}

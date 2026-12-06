package cli

import (
	"bytes"
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Zen1th53/marshal/internal/tmux"
)

// After this terminal detaches, the launcher says that Marshal keeps
// running and how to return; after a quit (the session or its control
// centre gone) or a failed attach it says nothing.
func TestNoteStillRunningAfterDetach(t *testing.T) {
	for _, c := range []struct {
		name      string
		session   bool
		paneDead  string
		attachErr error
		want      bool
	}{
		{"detached", true, "0 0", nil, true},
		{"quit ended the session", false, "", nil, false},
		{"control centre exited", true, "1 0", nil, false},
		{"attach failed", true, "0 0", errors.New("boom"), false},
	} {
		t.Run(c.name, func(t *testing.T) {
			dir := t.TempDir()
			has := "exit 1"
			if c.session {
				has = "exit 0"
			}
			script := "#!/bin/sh\ncase \"$1\" in\n  has-session) " + has + ";;\n  display-message) printf '%s\\n' '" + c.paneDead + "'; exit 0;;\nesac\nexit 0\n"
			fake := filepath.Join(dir, "tmux")
			if err := os.WriteFile(fake, []byte(script), 0o700); err != nil {
				t.Fatal(err)
			}
			tmux.SetBinaryPath(fake)
			t.Cleanup(tmux.ResetBinaryPath)
			var out bytes.Buffer
			cmd := &command{stdout: &out}
			cmd.noteStillRunning(context.Background(), "marshal-test", c.attachErr)
			if got := strings.Contains(out.String(), stillRunningLead) && strings.Contains(out.String(), "` in this folder to return."); got != c.want {
				t.Fatalf("notice printed %v, want %v: %q", got, c.want, out.String())
			}
		})
	}
}

// A v0.4.12 trial ran a Marshal by its full path while another `marshal`
// was installed; the detach hint said to run bare `marshal`, which would
// have opened the other one. The hint names the command that returns.
func TestReturnCommandNamesTheProgramThatWasStarted(t *testing.T) {
	dir := t.TempDir()
	mine := filepath.Join(dir, "build", "marshal")
	other := filepath.Join(dir, "bin", "marshal")
	for _, p := range []string{mine, other} {
		if err := os.MkdirAll(filepath.Dir(p), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(p), 0o700); err != nil {
			t.Fatal(err)
		}
	}
	link := filepath.Join(dir, "link", "marshal")
	if err := os.MkdirAll(filepath.Dir(link), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(mine, link); err != nil {
		t.Fatal(err)
	}
	onPath := func(found string) func(string) (string, error) {
		return func(name string) (string, error) {
			if found == "" || name != "marshal" {
				return "", errors.New("not found")
			}
			return found, nil
		}
	}
	for _, c := range []struct {
		name, arg0, exe, path, want string
	}{
		{"the installed marshal, by name", "marshal", mine, mine, "marshal"},
		{"installed through a link", "marshal", mine, link, "marshal"},
		{"by full path, another marshal on PATH", mine, mine, other, mine},
		{"by full path, none on PATH", mine, mine, "", mine},
		{"by full path, the same one on PATH", mine, mine, mine, "marshal"},
		{"unknown program file", "marshal", "", other, "marshal"},
	} {
		if got := returnCommand(c.arg0, c.exe, onPath(c.path)); got != c.want {
			t.Errorf("%s: %q, want %q", c.name, got, c.want)
		}
	}
	spaced := filepath.Join(dir, "my builds", "marshal")
	if got := returnCommand(spaced, spaced, onPath("")); got != "'"+spaced+"'" {
		t.Errorf("a path with a space is not quoted: %q", got)
	}
	if got := stillRunningNotice(mine); got != "Marshal keeps running — run `"+mine+"` in this folder to return." {
		t.Errorf("notice = %q", got)
	}
}

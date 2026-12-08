package cli

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Zen1th53/marshal/internal/tmux"
)

type olderSeams struct {
	confirm                           bool
	live                              bool
	killed, attached, sessionsChecked []string
}

func (s *olderSeams) install(t *testing.T) {
	t.Helper()
	sockets, find, run, attach, held, confirm := olderControlCentreSockets, olderControlCentreFind, olderControlCentreRun, olderControlCentreAttach, olderControlCentreHeld, olderControlCentreConfirm
	t.Cleanup(func() {
		olderControlCentreSockets, olderControlCentreFind, olderControlCentreRun, olderControlCentreAttach, olderControlCentreHeld, olderControlCentreConfirm = sockets, find, run, attach, held, confirm
	})
	olderControlCentreSockets = func() []string { return []string{"/tmp/old-tmpdir/tmux-1/default"} }
	olderControlCentreFind = func(_ context.Context, session string, sockets []string) string {
		s.sessionsChecked = append(s.sessionsChecked, session)
		return sockets[0]
	}
	olderControlCentreRun = func(_ context.Context, socket string, args ...string) ([]byte, error) {
		switch args[0] {
		case "list-panes":
			return []byte("1 $2 1 0 123 marshal 1"), nil
		case "if-shell":
			s.killed = append(s.killed, socket+" "+args[len(args)-1])
		}
		return nil, nil
	}
	olderControlCentreAttach = func(_ context.Context, socket, session string, _ io.Reader, _, _ io.Writer) error {
		s.attached = append(s.attached, socket+" "+session)
		return nil
	}
	olderControlCentreHeld = func(string) bool { return false }
	olderControlCentreConfirm = func(*command) bool { return s.confirm }
	stubCentreChild(t, func(int) bool { return s.live })
}

func TestOlderControlCentreRecovery(t *testing.T) {
	for _, tc := range []struct {
		name                   string
		live, confirm, replace bool
	}{
		{"live, accept", true, true, true},
		{"live, decline", true, false, false},
		{"dead", false, false, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s := &olderSeams{confirm: tc.confirm, live: tc.live}
			s.install(t)
			root := t.TempDir()
			lock, err := os.Create(filepath.Join(root, "lock"))
			if err != nil {
				t.Fatal(err)
			}
			defer lock.Close()
			c := &command{stdin: strings.NewReader(""), stdout: io.Discard, stderr: io.Discard}
			started := false
			err = c.attachOrReplaceOlderCentre(t.Context(), root, "old", "/tmp/old-tmpdir/tmux-1/default", lock, func() error {
				started = true
				return nil
			})
			if err != nil || started != tc.replace || (len(s.killed) == 1) != tc.replace || (len(s.attached) == 1) == tc.replace {
				t.Fatalf("started=%v killed=%v attached=%v err=%v", started, s.killed, s.attached, err)
			}
		})
	}
}

func TestConfirmReplaceOlderDefaultsToYes(t *testing.T) {
	for input, want := range map[string]bool{"\n": true, "y\n": true, "n\n": false, "": false} {
		var errOut bytes.Buffer
		c := &command{stdin: strings.NewReader(input), stderr: &errOut}
		if got := c.confirmReplaceOlder(); got != want {
			t.Errorf("%q: replace = %v, want %v", input, got, want)
		}
		if !strings.Contains(errOut.String(), "[Y/n]") || !strings.Contains(errOut.String(), "another tmux server") {
			t.Errorf("%q: question not asked plainly: %q", input, errOut.String())
		}
	}
}

// The launch outside tmux asks before opening a new session: with an older
// control centre elsewhere and no yes, it attaches there and never starts a
// second session beside it.
func TestLaunchAttachesToOlderControlCentreElsewhere(t *testing.T) {
	tempDir := t.TempDir()
	logFile := filepath.Join(tempDir, "tmux_argv.log")
	fakeTmux := filepath.Join(tempDir, "tmux")
	script := fmt.Sprintf("#!/bin/sh\necho \"$@\" >> %q\ncase \"$1\" in\n  has-session) exit 1 ;;\n  *) exit 0 ;;\nesac\n", logFile)
	if err := os.WriteFile(fakeTmux, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	tmux.SetBinaryPath(fakeTmux)
	defer tmux.ResetBinaryPath()
	t.Setenv("TMUX", "")
	t.Setenv("TMUX_PANE", "")
	t.Setenv("MARSHAL_TEST_FORCE_TMUX_LAUNCH", "1")
	s := &olderSeams{live: true}
	s.install(t)

	repo := cliRepo(t)
	var stdout, stderr bytes.Buffer
	if code := Execute(context.Background(), repo.Path(), []string{"init"}, strings.NewReader(""), &stdout, &stderr); code != 0 {
		t.Fatalf("init failed: %s", stderr.String())
	}
	stderr.Reset()
	if code := Execute(context.Background(), repo.Path(), []string{"tui"}, strings.NewReader(""), &stdout, &stderr); code != 0 {
		skipMissingGovernedSandbox(t, stderr.String())
		t.Fatalf("tui failed: code=%d stderr=%s", code, stderr.String())
	}
	session := tmux.SessionName(repo.Path())
	if len(s.sessionsChecked) != 1 || s.sessionsChecked[0] != session {
		t.Fatalf("looked for %v, want %s", s.sessionsChecked, session)
	}
	if len(s.attached) != 1 {
		t.Fatalf("did not attach to the older control centre: %v", s.attached)
	}
	data, _ := os.ReadFile(logFile)
	if strings.Contains(string(data), "new-session") {
		t.Fatalf("a second control centre was started beside the older one:\n%s", data)
	}
}

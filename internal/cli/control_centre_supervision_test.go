package cli

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/Zen1th53/marshal/internal/bugreport"
	"github.com/Zen1th53/marshal/internal/cloud"
	"github.com/Zen1th53/marshal/internal/crashsend"
	"github.com/Zen1th53/marshal/internal/marshal"
	"github.com/Zen1th53/marshal/internal/statepath"
	"github.com/Zen1th53/marshal/internal/tmux"
)

func stubCentreChild(t *testing.T, alive func(int) bool) {
	t.Helper()
	old := centreChildAlive
	t.Cleanup(func() { centreChildAlive = old })
	centreChildAlive = func(_ context.Context, pid int) (bool, error) { return alive(pid), nil }
}

// Some launcher tests exercise argv without starting a tmux server.
func stubLiveCentre(t *testing.T) {
	t.Helper()
	old := centreStatus
	t.Cleanup(func() { centreStatus = old })
	centreStatus = func(context.Context, centreCommand, string) (controlCentreSession, error) {
		return controlCentreSession{server: "10", id: "$1", shell: 11}, nil
	}
	stubCentreChild(t, func(int) bool { return true })
}

func TestDeadInnerSessionStartsFresh(t *testing.T) {
	root := t.TempDir()
	script := filepath.Join(root, "tmux")
	log := filepath.Join(root, "tmux.log")
	t.Setenv("TMUX", "")
	t.Setenv("TMUX_TMPDIR", t.TempDir())
	t.Setenv("FAKE_TMUX_LOG", log)
	t.Setenv("FAKE_TMUX_FRESH", filepath.Join(root, "fresh"))
	if err := os.WriteFile(script, []byte(`#!/bin/sh
echo "$*" >> "$FAKE_TMUX_LOG"
case "$1" in
list-panes)
	if [ -f "$FAKE_TMUX_FRESH" ]; then
		echo '10 $2 1 0 222 marshal 1'
	else
		# A pane shell still exists but its real Marshal child is gone.
		echo '10 $1 1 0 111 marshal 1'
		echo '10 $1 1 0 121 marshal 0'
	fi ;;
new-session) touch "$FAKE_TMUX_FRESH" ;;
esac
`), 0700); err != nil {
		t.Fatal(err)
	}
	tmux.SetBinaryPath(script)
	t.Cleanup(tmux.ResetBinaryPath)
	stubCentreChild(t, func(pid int) bool { return pid == 222 })
	c := command{root: root, stdout: io.Discard, stderr: io.Discard}
	if err := c.launchOrAttachTmux(t.Context(), root, nil); err != nil {
		t.Fatal(err)
	}
	out, err := os.ReadFile(log)
	if err != nil {
		t.Fatal(err)
	}
	commands := string(out)
	kill := strings.Index(commands, "kill-session -t $1")
	start := strings.Index(commands, "new-session -d")
	attach := strings.Index(commands, "attach-session -d -t $2")
	if kill < 0 || start < kill || attach < start || strings.Contains(commands, "attach-session -d -t $1") {
		t.Fatalf("dead session was not replaced before attaching:\n%s", commands)
	}
}

func TestControlCentreDeathDetachesAndReports(t *testing.T) {
	t.Run("status recorded", func(t *testing.T) { testCentreDeath(t, true) })
	t.Run("shell killed as well", func(t *testing.T) { testCentreDeath(t, false) })
}

func testCentreDeath(t *testing.T, statusWritten bool) {
	root := t.TempDir()
	const id = "attempt"
	centre := controlCentreSession{server: "10", id: "$1", shell: 123, instance: id}
	var alive atomic.Bool
	alive.Store(true)
	stubCentreChild(t, func(int) bool { return alive.Load() })
	killed := make(chan struct{}, 1)
	run := func(_ context.Context, args ...string) ([]byte, error) {
		switch args[0] {
		case "list-panes":
			return []byte("10 $1 1 0 123 marshal 1 " + id), nil
		case "if-shell":
			select {
			case killed <- struct{}{}:
			default:
			}
		}
		return nil, nil
	}
	attach := func(ctx context.Context, session string, _ io.Reader, _, _ io.Writer) error {
		if session != "$1" {
			t.Fatalf("attach target = %s", session)
		}
		if statusWritten {
			_, path := tuiChildPaths(root)
			if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(path, []byte("137\nreports-disabled\n"+id+"\n"), 0600); err != nil {
				t.Fatal(err)
			}
		}
		alive.Store(false)
		select {
		case <-killed:
			return nil
		case <-ctx.Done():
			return ctx.Err()
		}
	}
	ctx, cancel := context.WithTimeout(t.Context(), 3*time.Second)
	defer cancel()
	c := command{root: root, stdout: io.Discard, stderr: io.Discard}
	err := c.attachControlCentre(ctx, root, "marshal-project", run, centre, attach)
	if err == nil || !strings.Contains(err.Error(), "Your work is kept. Run marshal here") ||
		strings.Contains(err.Error(), "\n") || statusWritten && !strings.Contains(err.Error(), "status 137") {
		t.Fatalf("crash message: %v", err)
	}
}

func TestCrashPromptKeyReturnsOnEnterNoAndInterrupt(t *testing.T) {
	for _, tc := range []struct {
		name, keys, want string
	}{
		{"enter", "\r", ""}, {"no", "n", "n"}, {"interrupt", "\x03", ""},
		{"timeout", "", ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r, w, err := os.Pipe()
			if err != nil {
				t.Fatal(err)
			}
			defer r.Close()
			defer w.Close()
			if _, err := io.WriteString(w, tc.keys); err != nil {
				t.Fatal(err)
			}
			if got := readCrashKeyFD(t.Context(), int(r.Fd()), 100*time.Millisecond); got != tc.want {
				t.Fatalf("answer = %q, want %q", got, tc.want)
			}
		})
	}
}

func TestCentreInstanceProcess(t *testing.T) {
	if os.Getenv("MARSHAL_TEST_CENTRE_HELPER") != "1" {
		return
	}
	time.Sleep(30 * time.Second)
}

func TestReapOnlyRecordedCentreInstance(t *testing.T) {
	root := t.TempDir()
	if err := os.MkdirAll(statepath.Path(root, "runtime"), 0700); err != nil {
		t.Fatal(err)
	}
	id, err := newCentreInstance(root)
	if err != nil {
		t.Fatal(err)
	}
	other := exec.Command(os.Args[0], "-test.run=^TestCentreInstanceProcess$")
	other.Dir = t.TempDir()
	other.Env = append(os.Environ(), centreInstanceEnv+"="+id, "MARSHAL_TEST_CENTRE_HELPER=1")
	if err := other.Start(); err != nil {
		t.Fatal(err)
	}
	done := make(chan struct{})
	var exitErr error
	go func() {
		exitErr = other.Wait()
		close(done)
	}()
	t.Cleanup(func() {
		_ = other.Process.Kill()
		<-done
	})
	var report bytes.Buffer
	if err := reapCentreInstance(t.Context(), root, &report); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(report.String(), "skipped") {
		t.Fatalf("missing legacy skip notice: %s", &report)
	}
	select {
	case <-done:
		t.Fatalf("cleanup signalled an unrecorded process in another project: %v", exitErr)
	case <-time.After(100 * time.Millisecond):
	}
}

func TestControlCentreResultUsesItsOwnGeneration(t *testing.T) {
	root := t.TempDir()
	_, status := tuiChildPaths(root)
	if err := os.MkdirAll(filepath.Dir(status), 0700); err != nil {
		t.Fatal(err)
	}
	for file, text := range map[string]string{status: "99\nreports-disabled\nnew\n", status + ".1": "137\nreports-disabled\nold\n"} {
		if err := os.WriteFile(file, []byte(text), 0600); err != nil {
			t.Fatal(err)
		}
	}
	err, found := tuiChildInstanceResult(root, "old", nil)
	if !found || !strings.Contains(fmt.Sprint(err), "137") {
		t.Fatalf("selected the wrong attempt: %v", err)
	}
}

func TestCrashPromptUsesOnlyCurrentFailure(t *testing.T) {
	root := t.TempDir()
	ring := bugreport.Ring{Dir: t.TempDir()}
	rec, err := ring.Record(bugreport.Failure{Kind: bugreport.KindTUIExit, ErrorClass: "exit_137", ProjectRoot: root})
	if err != nil {
		t.Fatal(err)
	}
	sender := crashsend.New(ring.Dir, "test")
	sender.Config = func() cloud.Config { return cloud.Config{Endpoint: "https://example.invalid"} }
	sender.PreferencesPath = func() (string, error) { return filepath.Join(root, "prefs.json"), nil }
	var out bytes.Buffer
	c := command{root: root, stdin: strings.NewReader("n"), stderr: &out}
	c.askCrashReports(t.Context(), sender, "other-instance")
	if out.Len() != 0 {
		t.Fatal("asked about a different instance")
	}
	c.root = t.TempDir()
	c.askCrashReports(t.Context(), sender, rec.ID)
	if out.Len() != 0 {
		t.Fatal("asked about another project")
	}
	c.root = root
	c.askCrashReports(t.Context(), sender, rec.ID)
	if !strings.Contains(out.String(), rec.ID) {
		t.Fatalf("did not ask about this failure: %s", &out)
	}
}

// The session Marshal ran in is closed after Marshal itself has ended, so the
// rules file of a Codex session in it is removed here.
func TestControlCentreExitRemovesCodexRule(t *testing.T) {
	root := t.TempDir()
	ended := exec.Command("true")
	if err := ended.Run(); err != nil {
		t.Fatal(err)
	}
	rules := filepath.Join(root, ".codex", "rules")
	if err := os.MkdirAll(rules, 0700); err != nil {
		t.Fatal(err)
	}
	own := filepath.Join(rules, "default.rules")
	left := filepath.Join(rules, "marshal-session-1.rules")
	for path, text := range map[string]string{
		own: "# mine\n",
		left: fmt.Sprintf("# Written by Marshal for one Codex session and removed when it ends.\n# marshal-pid=%d folders=0\n%s",
			ended.Process.Pid, marshal.CodexRootDenyRule()),
	} {
		if err := os.WriteFile(path, []byte(text), 0600); err != nil {
			t.Fatal(err)
		}
	}
	c := &command{stdout: io.Discard, stderr: io.Discard}
	if err := c.controlCentreExit(root, "", nil, true); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(left); !os.IsNotExist(err) {
		t.Fatalf("the ended session's rules file is still there: %v", err)
	}
	if data, err := os.ReadFile(own); err != nil || string(data) != "# mine\n" {
		t.Fatalf("owner's rules file: %q, %v", data, err)
	}
}

package cli

import (
	"bytes"
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"

	"github.com/Zen1th53/marshal/internal/api"
	"github.com/Zen1th53/marshal/internal/legacycentre"
	"github.com/Zen1th53/marshal/internal/project"
	"github.com/Zen1th53/marshal/internal/workerlaunch"
)

// realHost lets a start in this test find or start a real host.
func realHost(t *testing.T) {
	t.Helper()
	previous := connectHost
	connectHost = attachHost
	t.Cleanup(func() { connectHost = previous })
}

func openAndLeave(t *testing.T, root string) (stdout, stderr string) {
	t.Helper()
	var out, errs bytes.Buffer
	if code := Execute(t.Context(), root, nil, strings.NewReader("/quit\n"), &out, &errs); code != 0 {
		skipMissingGovernedSandbox(t, errs.String())
		t.Fatalf("code=%d stdout=%q stderr=%q", code, out.String(), errs.String())
	}
	return out.String(), errs.String()
}

// Marshal started inside the owner's own tmux opens there as any other program.
// It calls tmux never, and the next terminal joins the host of the first.
func TestMarshalOpensTheBoardOfOneHostWithoutTmux(t *testing.T) {
	root, layout := hostTestProject(t)
	realHost(t)
	bin, calls := t.TempDir(), filepath.Join(t.TempDir(), "calls")
	if err := os.WriteFile(filepath.Join(bin, "tmux"), []byte("#!/bin/sh\necho \"$@\" >> '"+calls+"'\nexit 1\n"), 0o700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
	socket := filepath.Join(t.TempDir(), "owner")
	t.Setenv("TMUX", socket+",4242,0")
	t.Setenv("TMUX_PANE", "%7")
	t.Setenv(workerlaunch.DeniedTmuxSocketEnv, "")

	openAndLeave(t, root)
	first := runningHostPID(layout)
	if first == 0 || syscall.Kill(first, 0) != nil {
		t.Fatal("no host is left after the terminal closed")
	}
	if os.Getenv("TMUX") != "" || os.Getenv("TMUX_PANE") != "" || os.Getenv(workerlaunch.DeniedTmuxSocketEnv) != socket {
		t.Fatalf("the window still has tmux, or lost the socket that workers may not reach: %q %q %q",
			os.Getenv("TMUX"), os.Getenv("TMUX_PANE"), os.Getenv(workerlaunch.DeniedTmuxSocketEnv))
	}
	var both sync.WaitGroup
	for range 2 {
		both.Go(func() { openAndLeave(t, root) })
	}
	both.Wait()
	if again := runningHostPID(layout); again != first || hostStarts(t, layout) != 1 {
		t.Fatalf("host %d became %d after %d starts", first, again, hostStarts(t, layout))
	}
	if called, err := os.ReadFile(calls); !os.IsNotExist(err) {
		t.Fatalf("tmux was called: %s %v", called, err)
	}
}

func skipMissingGovernedSandbox(t *testing.T, stderr string) {
	t.Helper()
	if strings.Contains(stderr, "Sandbox isolation is not available") {
		t.Skip("this machine has no worker sandbox")
	}
}

// Two terminals that open a new project together set it up once.
func TestTwoFirstStartsSetTheProjectUpOnce(t *testing.T) {
	t.Setenv(acceptSetupEnv, "1")
	root := gitDirectory(t)
	var both sync.WaitGroup
	for range 2 {
		both.Go(func() {
			c := command{root: root, stdin: strings.NewReader(""), stdout: io.Discard, stderr: io.Discard}
			if _, ok, err := c.setUpProject(t.Context()); err != nil || !ok {
				t.Errorf("setup: %v %v", ok, err)
			}
		})
	}
	both.Wait()
	if n := strings.Count(testGit(t, root, "log", "--format=%s"), initCommitSubject); n != 1 {
		t.Fatalf("%d setup commits", n)
	}
}

func TestJoinOlderOrOtherwiseHeldProject(t *testing.T) {
	root := initProject(t)
	t.Setenv("HOME", t.TempDir())
	previous, detect, interactive := connectHost, legacyDetect, legacyInteractive
	t.Cleanup(func() { connectHost, legacyDetect, legacyInteractive = previous, detect, interactive })
	answers := ""
	var asked hostRequest
	join := func(state legacycentre.Centre, host hostAttachment, answer error) (*command, bool, error) {
		legacyDetect = func(string) (legacycentre.Centre, error) { return state, nil }
		connectHost = func(_ context.Context, _ string, r hostRequest) (hostAttachment, error) {
			asked = r
			return host, answer
		}
		c := &command{root: root, stdin: strings.NewReader(answers), stdout: io.Discard, stderr: io.Discard}
		ok, err := c.joinProjectHost(t.Context(), root)
		return c, ok, err
	}
	// The same format: the older host is used, and the owner is told.
	c, ok, err := join(legacycentre.Centre{}, hostAttachment{Older: true, Version: "v1.1.0"}, nil)
	if err != nil || !ok || !strings.Contains(c.workspaceNotice, "v1.1.0") {
		t.Fatalf("older host: %v %v %q", ok, err, c.workspaceNotice)
	}
	// One that was started by hand does not end by itself, and before 1.1.0 it did
	// not say its version.
	c, ok, err = join(legacycentre.Centre{}, hostAttachment{Older: true, ByHand: true}, nil)
	if err != nil || !ok || !strings.Contains(c.workspaceNotice, "an earlier version") || !strings.Contains(c.workspaceNotice, "stop it where it runs") || strings.Contains(c.workspaceNotice, "five minutes") {
		t.Fatalf("host started by hand: %v %v %q", ok, err, c.workspaceNotice)
	}
	if _, ok, err = join(legacycentre.Centre{}, hostAttachment{Older: true, OlderState: true}, nil); ok || err == nil || !strings.Contains(err.Error(), "Nothing was stopped") {
		t.Fatalf("host with an earlier format: %v %v", ok, err)
	}
	// What differs between this terminal and the host is said, not hidden.
	c, ok, err = join(legacycentre.Centre{}, hostAttachment{Ending: true, Edition: "governed", NotReached: "MARSHAL_OPENCODE_MODEL"}, nil)
	if err != nil || !ok || !strings.Contains(c.workspaceNotice, "finishing its work") || !strings.Contains(c.workspaceNotice, "governed edition") || !strings.Contains(c.workspaceNotice, "MARSHAL_OPENCODE_MODEL set in this terminal") {
		t.Fatalf("a host that differs: %v %v %q", ok, err, c.workspaceNotice)
	}
	// Somebody holds the project and does not answer yet: a host may be starting.
	if _, ok, err = join(legacycentre.Centre{State: legacycentre.Held}, hostAttachment{}, nil); err != nil || !ok || asked.NewConversation {
		t.Fatalf("held project: %v %v", ok, err)
	}
	// A conversation of an earlier Marshal may still be open.
	left := legacycentre.Centre{State: legacycentre.Leftover, Processes: []legacycentre.Process{{PID: 4242, Kind: legacycentre.Chat}}}
	if _, ok, err = join(left, hostAttachment{}, errors.New("must not be asked")); err != nil || ok {
		t.Fatalf("left conversation, no terminal to ask in: %v %v", ok, err)
	}
	legacyInteractive = func(*command) bool { return true }
	answers = "1\n"
	if _, ok, err = join(left, hostAttachment{}, nil); err != nil || !ok || !asked.NewConversation {
		t.Fatalf("left conversation: %v %v new=%v", ok, err, asked.NewConversation)
	}
	legacyInteractive, answers = interactive, ""
	if _, ok, err = join(legacycentre.Centre{State: legacycentre.Running}, hostAttachment{}, errors.New("must not be asked")); err != nil || ok {
		t.Fatalf("an earlier Marshal runs: %v %v", ok, err)
	}
}

// A host that crashed is started again once; one that ended in order was
// stopped on purpose and stays so.
func TestLostHostIsStartedAgainOnlyAfterACrash(t *testing.T) {
	root := initProject(t)
	home, err := os.MkdirTemp("", "op-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(home) })
	t.Setenv("HOME", home)
	layout, err := project.Discover(root)
	if err != nil {
		t.Fatal(err)
	}
	client, err := api.NewOperatorClient(layout.RuntimeDir)
	if err != nil {
		t.Fatal(err)
	}
	previous, every := connectHost, hostLostEvery
	t.Cleanup(func() { connectHost, hostLostEvery = previous, every })
	hostLostEvery = 5 * time.Millisecond
	starts := 0
	connectHost = func(context.Context, string, hostRequest) (hostAttachment, error) {
		starts++
		return hostAttachment{}, nil
	}
	lose := func(want string) {
		t.Helper()
		ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
		defer cancel()
		last := ""
		watchHost(ctx, layout, client, func(text string) {
			if last = text; text == want {
				cancel()
			}
		})
		if last != want {
			t.Fatalf("told %q, want %q", last, want)
		}
	}
	lose(hostStoppedNote)
	if starts != 0 {
		t.Fatal("a stopped host was started again")
	}
	if err := os.WriteFile(layout.PID, []byte("99999999\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	lose(hostRestartedNote)
	if starts != 1 {
		t.Fatalf("%d starts after a crash", starts)
	}
}

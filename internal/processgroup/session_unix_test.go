//go:build linux || darwin

package processgroup

import (
	"bytes"
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"

	"golang.org/x/sys/unix"
)

func startTestSession(t *testing.T, cmd *exec.Cmd, options SessionOptions) *Session {
	t.Helper()
	s, err := StartSession(cmd, options)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = s.Stop() })
	return s
}

func waitFile(t *testing.T, path string) {
	t.Helper()
	for deadline := time.Now().Add(20 * time.Second); ; time.Sleep(10 * time.Millisecond) {
		if _, err := os.Stat(path); err == nil {
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("%s never appeared", filepath.Base(path))
		}
	}
}

func TestSessionStopLeavesNothing(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	cmd := roleCommand("worker", dir)
	cmd.WaitDelay = 3 * time.Second
	stdin, err := cmd.StdinPipe()
	if err != nil {
		t.Fatal(err)
	}
	s := startTestSession(t, cmd, SessionOptions{Stdin: stdin})
	if cmd.WaitDelay != 3*time.Second {
		t.Errorf("wait delay became %s", cmd.WaitDelay)
	}
	if session, err := unix.Getsid(s.PID()); err != nil || session != s.PID() {
		t.Errorf("the child is not in a terminal session of its own: %d, %v", session, err)
	}
	roleRecord(dir, "supervisor", s.PID())
	tree := readTree(t, dir)
	// Several callers stop at once, as Close and the end of a context do.
	var stops sync.WaitGroup
	for range 8 {
		stops.Go(func() {
			if err := s.Stop(); err != nil {
				t.Error(err)
			}
			for _, ref := range tree.all() {
				if isRunning(ref) {
					t.Errorf("%+v still runs after Stop", ref)
				}
			}
		})
	}
	stops.Wait()
	if err := s.Wait(); err == nil {
		t.Error("a stopped provider reports success")
	}
	if _, err := stdin.Write([]byte("x")); err == nil {
		t.Error("the input is still open")
	}
	if err := errors.Join(s.Stop(), s.Stop()); err != nil {
		t.Errorf("a repeated stop: %v", err)
	}
}

func TestSessionEndsWithItsContext(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	cmd := exec.CommandContext(ctx, roleCommand("worker", dir).Path, ownedTestRole, "worker", dir)
	s := startTestSession(t, cmd, SessionOptions{})
	roleRecord(dir, "supervisor", s.PID())
	tree := readTree(t, dir)
	cancel()
	if err := s.Wait(); err == nil {
		t.Error("a cancelled provider reports success")
	}
	waitGoneRefs(t, tree.all()...)
}

// A provider saves its conversation when it is asked to stop. That takes longer
// than the few milliseconds a worker gets on Linux.
func TestSessionLetsTheProviderFinish(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	cmd := exec.Command("/bin/sh", "-c", `trap 'sleep 0.05; echo saved > saved; exit 3' TERM; echo ready > ready; while :; do sleep 0.02; done`)
	cmd.Dir = dir
	s := startTestSession(t, cmd, SessionOptions{})
	waitFile(t, filepath.Join(dir, "ready"))
	if err := s.Stop(); err != nil {
		t.Fatal(err)
	}
	waitFile(t, filepath.Join(dir, "saved"))
	var exit *exec.ExitError
	if err := s.Wait(); !errors.As(err, &exit) || exit.ExitCode() != 3 {
		t.Errorf("the provider's own exit was lost: %v", err)
	}
}

func TestSessionThatEndedIsLeftAlone(t *testing.T) {
	t.Parallel()
	s := startTestSession(t, exec.Command("/bin/sh", "-c", "exit 7"), SessionOptions{})
	var exit *exec.ExitError
	for range 2 {
		if err := s.Wait(); !errors.As(err, &exit) || exit.ExitCode() != 7 {
			t.Fatalf("exit: %v", err)
		}
	}
	if err := s.Stop(); err != nil {
		t.Fatal(err)
	}
	if _, err := StartSession(exec.Command(filepath.Join(t.TempDir(), "missing")), SessionOptions{}); err != nil {
		t.Fatalf("a missing program is reported by its supervisor: %v", err)
	}
}

// SessionOutput takes the place of cmd.Output, so both must report the same.
func TestSessionOutputReportsLikeOutput(t *testing.T) {
	t.Parallel()
	for name, script := range map[string]string{
		"success":      `echo answer; echo note >&2`,
		"failure":      `echo part; echo reason >&2; exit 4`,
		"long failure": `i=0; while [ $i -lt 9000 ]; do echo "line $i of the error output" >&2; i=$((i+1)); done; exit 5`,
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			want, wantErr := exec.Command("/bin/sh", "-c", script).Output()
			got, gotErr := SessionOutput(exec.Command("/bin/sh", "-c", script))
			if !bytes.Equal(got, want) {
				t.Errorf("output %q, want %q", got, want)
			}
			var wantExit, gotExit *exec.ExitError
			if errors.As(wantErr, &wantExit) != errors.As(gotErr, &gotExit) {
				t.Fatalf("error %v, want %v", gotErr, wantErr)
			}
			if wantExit != nil && (gotExit.ExitCode() != wantExit.ExitCode() || !bytes.Equal(gotExit.Stderr, wantExit.Stderr)) {
				t.Errorf("exit %d with %d bytes, want %d with %d", gotExit.ExitCode(), len(gotExit.Stderr), wantExit.ExitCode(), len(wantExit.Stderr))
			}
		})
	}
}

// recordedChildren is what a host has written down.
type recordedChildren struct {
	mu    sync.Mutex
	last  []ChildRecord
	fail  bool
	saves int
}

func (r *recordedChildren) save(records []ChildRecord) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.saves++
	if r.fail {
		return errors.New("disk full")
	}
	r.last = records
	return nil
}

func (r *recordedChildren) wait(t *testing.T, ok func([]ChildRecord) bool) []ChildRecord {
	t.Helper()
	for deadline := time.Now().Add(20 * time.Second); ; time.Sleep(10 * time.Millisecond) {
		r.mu.Lock()
		last := r.last
		r.mu.Unlock()
		if ok(last) {
			return last
		}
		if time.Now().After(deadline) {
			t.Fatalf("recorded: %+v", last)
		}
	}
}

// The crash that no lifeline survives: host and supervisor are both killed. The
// next host finds the worker and the tool in its own session by what was
// written down.
func TestNextHostFindsWhatACrashLeft(t *testing.T) {
	var book recordedChildren
	children, err := FollowChildren(book.save)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(children.Close)
	if _, err := FollowChildren(book.save); err == nil {
		t.Fatal("two lists follow the same children")
	}
	dir := t.TempDir()
	cmd := roleCommand("worker", dir)
	program := filepath.Base(cmd.Path)
	release, err := WrapOwned(cmd)
	if err != nil {
		t.Fatal(err)
	}
	if err := Start(cmd); err != nil {
		t.Fatal(err)
	}
	book.mu.Lock()
	first := slices.Clone(book.last)
	book.mu.Unlock()
	if len(first) != 1 || first[0].Supervisor.PID != cmd.Process.Pid || first[0].Program != program {
		t.Fatalf("the child is not recorded when its start returns: %+v", first)
	}
	roleRecord(dir, "supervisor", cmd.Process.Pid)
	tree := readTree(t, dir)
	records := book.wait(t, func(records []ChildRecord) bool {
		if len(records) != 1 {
			return false
		}
		for _, ref := range tree.all()[1:] {
			if !slices.Contains(records[0].Below, ref) {
				return false
			}
		}
		return true
	})

	if err := cmd.Process.Kill(); err != nil {
		t.Fatal(err)
	}
	_ = cmd.Wait()
	wantRunning(t, tree.sessionTool)
	// The host is gone in this story, so nobody has released the child yet.

	reused := slices.Clone(records)
	reused[0].Supervisor.Start += "1"
	reused[0].Below = nil
	for _, ref := range records[0].Below {
		reused[0].Below = append(reused[0].Below, Reference{ref.PID, ref.Start + "1"})
	}
	if stopped, left := StopLeftovers(t.Context(), reused); stopped != 0 || len(left) != 0 {
		t.Fatalf("reused PIDs: stopped %d, left %+v", stopped, left)
	}
	wantRunning(t, tree.sessionTool)
	stopped, left := StopLeftovers(t.Context(), records)
	if stopped != 1 || len(left) != 0 {
		t.Fatalf("stopped %d, left %+v", stopped, left)
	}
	waitGoneRefs(t, tree.all()...)
	release()
	book.wait(t, func(records []ChildRecord) bool { return len(records) == 0 })
}

// When only the supervisor is killed, the host stops what it left behind.
func TestKilledSupervisorLeavesNoTools(t *testing.T) {
	var book recordedChildren
	children, err := FollowChildren(book.save)
	if err != nil {
		t.Fatal(err)
	}
	defer children.Close()
	dir := t.TempDir()
	cmd := roleCommand("worker", dir)
	release, err := WrapOwned(cmd)
	if err != nil {
		t.Fatal(err)
	}
	if err := Start(cmd); err != nil {
		t.Fatal(err)
	}
	roleRecord(dir, "supervisor", cmd.Process.Pid)
	tree := readTree(t, dir)
	book.wait(t, func(records []ChildRecord) bool {
		return len(records) == 1 && slices.Contains(records[0].Below, tree.sessionTool)
	})
	if err := cmd.Process.Kill(); err != nil {
		t.Fatal(err)
	}
	_ = cmd.Wait()
	release()
	waitGoneRefs(t, tree.sessionTool)
	book.wait(t, func(records []ChildRecord) bool { return len(records) == 0 })
}

func TestChildrenAreSavedAgainAfterAFailure(t *testing.T) {
	book := recordedChildren{fail: true}
	children, err := FollowChildren(book.save)
	if err != nil {
		t.Fatal(err)
	}
	defer children.Close()
	s := startTestSession(t, exec.Command("/bin/sleep", "60"), SessionOptions{})
	book.mu.Lock()
	failed := book.saves
	book.fail = false
	book.mu.Unlock()
	if failed == 0 {
		t.Fatal("the start was not recorded")
	}
	book.wait(t, func(records []ChildRecord) bool { return len(records) == 1 })
	if err := s.Stop(); err != nil {
		t.Fatal(err)
	}
	_ = s.Wait()
	book.wait(t, func(records []ChildRecord) bool { return len(records) == 0 })
	// A command without a supervisor is not the host's to clean up later.
	plain := exec.Command("/bin/sleep", "60")
	if err := Start(plain); err != nil {
		t.Fatal(err)
	}
	defer func() { _ = plain.Process.Kill(); _ = plain.Wait() }()
	book.mu.Lock()
	defer book.mu.Unlock()
	if len(book.last) != 0 {
		t.Errorf("an unsupervised command was recorded: %+v", book.last)
	}
}

// Marshal can be started from a terminal that a worker opened. Cleaning up must
// not reach the terminal it runs in.
func TestLeftoverAboveThisProcessIsKept(t *testing.T) {
	parent, ok, err := ReferenceOf(syscall.Getppid())
	if err != nil || !ok {
		t.Skipf("the parent cannot be identified: %v", err)
	}
	if err := aboveSelf([]Reference{parent}); err == nil || !strings.Contains(err.Error(), "started from it") {
		t.Fatalf("the stop would reach this process: %v", err)
	}
	if err := aboveSelf([]Reference{{parent.PID, parent.Start + "1"}}); err != nil {
		t.Fatal(err)
	}
}

func TestBootIDIsStable(t *testing.T) {
	first, err := BootID()
	again, againErr := BootID()
	if err != nil || againErr != nil || first == "" || first != again {
		t.Fatalf("%q %v, %q %v", first, err, again, againErr)
	}
}

//go:build linux || darwin

package tmuxshim

import (
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
)

func exitCode(err error) int {
	var exit *exec.ExitError
	if errors.As(err, &exit) {
		return exit.ExitCode()
	}
	return -1
}

// recorder stands in for the test AssertNoCalls would fail.
type recorder struct {
	testing.TB
	errors int
}

func (r *recorder) Errorf(string, ...any) { r.errors++ }

func TestDirectCallIsRecordedAndFails(t *testing.T) {
	shim := Install(t)
	shim.AssertNoCalls()
	if path, err := exec.LookPath("tmux"); err != nil || path != filepath.Join(shim.Dir(), "tmux") {
		t.Fatalf("tmux resolves to %q, %v", path, err)
	}
	args := []string{"-V", "", "two words", "line\nbreak", `"$HOME" %s \0`}
	out, err := exec.Command("tmux", args...).CombinedOutput()
	if exitCode(err) != ExitCode || !strings.Contains(string(out), "not available") {
		t.Fatalf("the fake answered %q, %v", out, err)
	}
	calls := shim.Calls()
	if len(calls) != 1 || !slices.Equal(calls[0].Args, args) {
		t.Fatalf("recorded %v, want the arguments %q", calls, args)
	}
	if calls[0].ParentPID != os.Getpid() {
		t.Fatalf("parent %d, want this process, %d", calls[0].ParentPID, os.Getpid())
	}
	failing := &recorder{TB: t}
	(&Shim{t: failing, bin: shim.bin, calls: shim.calls}).AssertNoCalls()
	if failing.errors != 1 {
		t.Fatalf("AssertNoCalls reported %d calls, want 1", failing.errors)
	}
}

func TestCallFromAGrandchildIsRecorded(t *testing.T) {
	shim := Install(t)
	// Two shells deep, in the background, and with nothing kept from the
	// environment but a PATH without any other directory.
	cmd := exec.Command("/bin/sh", "-c", `/bin/sh -c 'tmux -V grandchild & wait $!; echo "status $?"; :'; :`)
	cmd.Env = []string{"PATH=" + shim.Dir()}
	out, err := cmd.CombinedOutput()
	if err != nil || !strings.Contains(string(out), "status 97") {
		t.Fatalf("the shells ended with %q, %v", out, err)
	}
	calls := shim.Calls()
	if len(calls) != 1 || !slices.Equal(calls[0].Args, []string{"-V", "grandchild"}) {
		t.Fatalf("recorded %v", calls)
	}
	if calls[0].ParentPID == os.Getpid() || calls[0].ParentPID == cmd.Process.Pid {
		t.Fatalf("the call came from process %d, not from a grandchild", calls[0].ParentPID)
	}
}

// A process ID can come round again: the second call must not end the script
// or overwrite the first one's record.
func TestReusedProcessIDKeepsBothRecords(t *testing.T) {
	shim := Install(t)
	// The shell claims the record of its own PID, then becomes the fake.
	cmd := exec.Command("/bin/sh", "-c", `printf '1\0/\0first\0end' >"$1/$$-0"; exec tmux second`, "sh", shim.calls)
	if err := cmd.Run(); exitCode(err) != ExitCode {
		t.Fatalf("the fake ended with %v", err)
	}
	var args []string
	for _, call := range shim.Calls() {
		args = append(args, call.Args...)
	}
	slices.Sort(args)
	if !slices.Equal(args, []string{"first", "second"}) {
		t.Fatalf("recorded %q", args)
	}
}

func TestCallsMadeTogetherAreAllRecorded(t *testing.T) {
	shim := Install(t)
	var wg sync.WaitGroup
	for range 20 {
		wg.Go(func() { _ = exec.Command("tmux", "-V").Run() })
	}
	wg.Wait()
	calls := shim.Calls()
	if len(calls) != 20 {
		t.Fatalf("%d calls recorded, want 20", len(calls))
	}
	for _, call := range calls {
		if !slices.Equal(call.Args, []string{"-V"}) {
			t.Fatalf("a mixed record: %v", call)
		}
	}
}

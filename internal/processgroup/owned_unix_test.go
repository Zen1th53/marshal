//go:build linux || darwin

package processgroup

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"
)

const ownedTestRole = "__test_owned_role"

// The test binary plays the host, the worker and its tools.
func init() {
	if len(os.Args) < 4 || os.Args[1] != ownedTestRole {
		return
	}
	dir := os.Args[3]
	switch os.Args[2] {
	case "tool":
		time.Sleep(2 * time.Minute)
	case "host": // a Marshal process that will be killed
		cmd := roleCommand("worker", dir)
		release, err := WrapOwned(cmd)
		roleMust(err)
		roleMust(cmd.Start())
		roleRecord(dir, "supervisor", cmd.Process.Pid)
		_ = cmd.Wait()
		release()
	case "worker":
		start := func(name string, attr *syscall.SysProcAttr) {
			cmd := roleCommand("tool", dir)
			cmd.SysProcAttr = attr
			roleMust(cmd.Start())
			roleRecord(dir, name, cmd.Process.Pid)
		}
		start("tool", nil)
		start("group-tool", &syscall.SysProcAttr{Setpgid: true})
		start("session-tool", &syscall.SysProcAttr{Setsid: true})
		roleRecord(dir, "worker", os.Getpid())
		time.Sleep(2 * time.Minute)
	case "identify": // identify <dir> <pid>: what another process reads
		pid, err := strconv.Atoi(os.Args[4])
		roleMust(err)
		roleRecord(dir, "identified", pid)
	}
	os.Exit(0)
}

func roleMust(err error) {
	if err != nil {
		println(err.Error())
		os.Exit(70)
	}
}

func roleCommand(role, dir string, args ...string) *exec.Cmd {
	return exec.Command(os.Args[0], append([]string{ownedTestRole, role, dir}, args...)...)
}

func roleRecord(dir, name string, pid int) {
	ref, ok, err := ReferenceOf(pid)
	roleMust(err)
	if !ok {
		roleMust(errors.New(name + " exited before it was recorded"))
	}
	raw, err := json.Marshal(ref)
	roleMust(err)
	path := filepath.Join(dir, name)
	roleMust(os.WriteFile(path+".tmp", raw, 0600))
	roleMust(os.Rename(path+".tmp", path))
}

// readRole waits for a recorded identity and makes sure the process does not
// outlive the test.
func readRole(t *testing.T, dir, name string) Reference {
	t.Helper()
	deadline := time.Now().Add(20 * time.Second)
	for {
		if raw, err := os.ReadFile(filepath.Join(dir, name)); err == nil {
			var ref Reference
			if err := json.Unmarshal(raw, &ref); err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { _ = signalReference(ref, syscall.SIGKILL) })
			return ref
		}
		if time.Now().After(deadline) {
			t.Fatalf("%s never started", name)
		}
		time.Sleep(10 * time.Millisecond)
	}
}

type ownedTree struct {
	supervisor, worker, tool, groupTool, sessionTool Reference
}

func readTree(t *testing.T, dir string) ownedTree {
	t.Helper()
	return ownedTree{
		supervisor: readRole(t, dir, "supervisor"), worker: readRole(t, dir, "worker"), tool: readRole(t, dir, "tool"),
		groupTool: readRole(t, dir, "group-tool"), sessionTool: readRole(t, dir, "session-tool"),
	}
}

func (o ownedTree) all() []Reference {
	return []Reference{o.supervisor, o.worker, o.tool, o.groupTool, o.sessionTool}
}

func (o ownedTree) escaped() []Reference { return []Reference{o.groupTool, o.sessionTool} }

// startOwned starts the fake worker from this process.
func startOwned(t *testing.T) (*exec.Cmd, ownedTree) {
	t.Helper()
	dir := t.TempDir()
	cmd := roleCommand("worker", dir)
	release, err := WrapOwned(cmd)
	if err != nil {
		t.Fatal(err)
	}
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	roleRecord(dir, "supervisor", cmd.Process.Pid)
	done := make(chan struct{})
	go func() { _ = cmd.Wait(); close(done) }()
	t.Cleanup(func() {
		release()
		select {
		case <-done:
		case <-time.After(10 * time.Second):
			t.Error("the supervisor outlived its lifeline")
		}
	})
	return cmd, readTree(t, dir)
}

func isRunning(ref Reference) bool {
	alive, err := RunningReference(ref)
	return alive || err != nil
}

func waitGoneRefs(t *testing.T, refs ...Reference) {
	t.Helper()
	deadline := time.Now().Add(10 * time.Second)
	for {
		left := slices.DeleteFunc(slices.Clone(refs), func(ref Reference) bool { return !isRunning(ref) })
		if len(left) == 0 {
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("processes still running: %+v", left)
		}
		time.Sleep(10 * time.Millisecond)
	}
}

func wantRunning(t *testing.T, refs ...Reference) {
	t.Helper()
	for _, ref := range refs {
		if alive, err := RunningReference(ref); err != nil || !alive {
			t.Fatalf("process %+v is not running (%v)", ref, err)
		}
	}
}

// checkEscaped states what happens to tools that left the worker's group when
// only the supervisor cleans up: the Linux subreaper collects them; on macOS
// they stay, and their recorded identity finds and stops them.
func checkEscaped(t *testing.T, tree ownedTree) {
	t.Helper()
	if runtime.GOOS != "linux" {
		wantRunning(t, tree.escaped()...)
		if left, err := StopOwned(tree.supervisor, StopOptions{Known: tree.escaped()}); err != nil {
			t.Fatalf("identity sweep left %+v: %v", left, err)
		}
	}
	waitGoneRefs(t, tree.escaped()...)
}

func TestOwnedWorkerEndsWithKilledHost(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	host := roleCommand("host", dir)
	if err := host.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = host.Process.Kill(); _ = host.Wait() })
	tree := readTree(t, dir)
	wantRunning(t, tree.all()...)
	if err := host.Process.Kill(); err != nil {
		t.Fatal(err)
	}
	_ = host.Wait()
	waitGoneRefs(t, tree.supervisor, tree.worker, tree.tool)
	checkEscaped(t, tree)
}

func TestOwnedSupervisorSIGTERMCleansGroup(t *testing.T) {
	t.Parallel()
	cmd, tree := startOwned(t)
	if err := cmd.Process.Signal(syscall.SIGTERM); err != nil {
		t.Fatal(err)
	}
	waitGoneRefs(t, tree.supervisor, tree.worker, tree.tool)
	checkEscaped(t, tree)
}

// A supervisor killed outright cannot clean up. The identities recorded
// before still lead to everything it left.
func TestStopOwnedAfterSupervisorWasKilled(t *testing.T) {
	t.Parallel()
	cmd, tree := startOwned(t)
	known, err := Descendants(tree.supervisor)
	if err != nil {
		t.Fatal(err)
	}
	if err := cmd.Process.Kill(); err != nil {
		t.Fatal(err)
	}
	waitGoneRefs(t, tree.supervisor)
	wantRunning(t, tree.tool, tree.groupTool, tree.sessionTool)
	if left, err := StopOwned(tree.supervisor, StopOptions{Known: known}); err != nil || len(left) != 0 {
		t.Fatalf("left %+v: %v", left, err)
	}
	waitGoneRefs(t, tree.all()...)
}

type closerFunc func() error

func (f closerFunc) Close() error { return f() }

func TestStopOwnedLeavesNothing(t *testing.T) {
	t.Parallel()
	_, tree := startOwned(t)
	closed := false
	left, err := StopOwned(tree.supervisor, StopOptions{Stdin: closerFunc(func() error {
		closed = true
		wantRunning(t, tree.all()...) // input closes before any signal
		return nil
	})})
	if err != nil || len(left) != 0 {
		t.Fatalf("left %+v: %v", left, err)
	}
	if !closed {
		t.Fatal("worker input was not closed")
	}
	waitGoneRefs(t, tree.all()...)
	// Stopping again is harmless.
	if left, err := StopOwned(tree.supervisor, StopOptions{Known: tree.all()}); err != nil || len(left) != 0 {
		t.Fatalf("second stop: %+v, %v", left, err)
	}
}

// A supervisor that does not react is killed together with the worker's
// groups, never alone.
func TestStopOwnedForcesHungSupervisor(t *testing.T) {
	t.Parallel()
	cmd, tree := startOwned(t)
	if err := cmd.Process.Signal(syscall.SIGSTOP); err != nil {
		t.Fatal(err)
	}
	if left, err := StopOwned(tree.supervisor, StopOptions{Grace: 200 * time.Millisecond}); err != nil || len(left) != 0 {
		t.Fatalf("left %+v: %v", left, err)
	}
	waitGoneRefs(t, tree.all()...)
}

func TestDescendantsFindsToolInOwnSession(t *testing.T) {
	t.Parallel()
	_, tree := startOwned(t)
	refs, err := Descendants(tree.supervisor)
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range tree.all()[1:] {
		if !slices.Contains(refs, want) {
			t.Errorf("%+v missing in %+v", want, refs)
		}
	}
	if slices.Contains(refs, tree.supervisor) {
		t.Error("the supervisor is listed as its own descendant")
	}
}

// A PID that now belongs to another process is neither signalled nor followed
// to its children, whether it is given as supervisor or as a known process.
func TestStopOwnedNeverSignalsReusedPID(t *testing.T) {
	t.Parallel()
	_, tree := startOwned(t)
	var stale []Reference
	for _, ref := range tree.all() {
		stale = append(stale, Reference{PID: ref.PID, Start: ref.Start + "1"})
	}
	if refs, err := Descendants(stale[0]); err != nil || len(refs) != 0 {
		t.Fatalf("reused PID has descendants %+v (%v)", refs, err)
	}
	for _, ref := range stale {
		if err := signalReference(ref, syscall.SIGKILL); err != nil {
			t.Fatal(err)
		}
	}
	if left, err := StopOwned(stale[0], StopOptions{Known: stale, Grace: 50 * time.Millisecond}); err != nil || len(left) != 0 {
		t.Fatalf("left %+v: %v", left, err)
	}
	time.Sleep(100 * time.Millisecond)
	wantRunning(t, tree.all()...)
	for _, ref := range []Reference{{}, {PID: tree.supervisor.PID}, {PID: 1, Start: "1"}} {
		if _, err := StopOwned(ref, StopOptions{}); err == nil {
			t.Errorf("incomplete identity %+v was accepted", ref)
		}
	}
	wantRunning(t, tree.all()...)
}

// The group of a worker that has exited is followed only while a verified
// member proves that its number was not reused.
func TestOwnedSetFollowsOnlyProvenGroups(t *testing.T) {
	worker, tool := Reference{900001, "1"}, Reference{900002, "2"}
	late, reused, child := Reference{900003, "3"}, Reference{900001, "9"}, Reference{900004, "9"}
	entry := func(ref Reference, parent, group int) processEntry { return processEntry{ref, parent, group} }

	set := newOwnedSet(worker, tool)
	set.update([]processEntry{entry(tool, 1, worker.PID), entry(late, 1, worker.PID)})
	if !set.running(tool) || !set.running(late) {
		t.Errorf("orphaned group members missing: %+v", set.live)
	}
	set = newOwnedSet(worker, tool)
	set.update([]processEntry{entry(reused, 1, worker.PID), entry(child, reused.PID, worker.PID)})
	if len(set.live) != 0 {
		t.Errorf("a reused group was followed: %+v", set.live)
	}
	// A member outside any owned group does not pull in that group.
	set = newOwnedSet(tool)
	set.update([]processEntry{entry(tool, 1, 900009), entry(late, 1, 900009)})
	if len(set.live) != 1 {
		t.Errorf("a foreign group was followed: %+v", set.live)
	}
}

// Every process must read the same identity for the same process, or a later
// Marshal could not recognise the workers of an earlier one.
func TestIdentityIsSameForEveryReader(t *testing.T) {
	t.Parallel()
	self, ok, err := ReferenceOf(os.Getpid())
	if err != nil || !ok {
		t.Fatal(ok, err)
	}
	dir := t.TempDir()
	if out, err := roleCommand("identify", dir, strconv.Itoa(self.PID)).CombinedOutput(); err != nil {
		t.Fatalf("%v: %s", err, out)
	}
	raw, err := os.ReadFile(filepath.Join(dir, "identified"))
	if err != nil {
		t.Fatal(err)
	}
	var other Reference
	if err := json.Unmarshal(raw, &other); err != nil || other != self {
		t.Errorf("another process read %+v, this one %+v (%v)", other, self, err)
	}
	table, err := processTable()
	if err != nil {
		t.Fatal(err)
	}
	if !slices.ContainsFunc(table, func(entry processEntry) bool {
		return entry.ref == self && entry.parent == os.Getppid() && entry.group == syscall.Getpgrp()
	}) {
		t.Errorf("%+v missing in the process table", self)
	}
}

// descriptorScript prints what the worker finds on descriptors 3 to 6.
const descriptorScript = `for fd in 3 4 5 6; do
if { true <&$fd; } 2>/dev/null; then IFS= read -r line <&$fd; echo "$fd=$line"; else echo "$fd=closed"; fi
done`

func descriptorCommand(t *testing.T) (*exec.Cmd, *strings.Builder) {
	t.Helper()
	cmd := exec.Command("/bin/sh", "-c", descriptorScript)
	for _, text := range []string{"first", "second"} {
		path := filepath.Join(t.TempDir(), text)
		if err := os.WriteFile(path, []byte(text+"\n"), 0600); err != nil {
			t.Fatal(err)
		}
		f, err := os.Open(path)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { f.Close() })
		cmd.ExtraFiles = append(cmd.ExtraFiles, f)
	}
	out := &strings.Builder{}
	cmd.Stdout, cmd.Stderr = out, out
	return cmd, out
}

const wantDescriptors = "3=first\n4=second\n5=closed\n6=closed\n"

// The worker sees its files where it expects them and nothing of the pipe.
func TestWrapOwnedKeepsDescriptorNumbers(t *testing.T) {
	t.Parallel()
	cmd, out := descriptorCommand(t)
	files := cmd.ExtraFiles
	release, err := WrapOwned(cmd)
	if err != nil {
		t.Fatal(err)
	}
	defer release()
	if err := cmd.Run(); err != nil {
		t.Fatalf("%v: %s", err, out)
	}
	if out.String() != wantDescriptors {
		t.Errorf("worker saw:\n%s", out)
	}
	if len(files) != 2 {
		t.Errorf("the caller's file list changed: %d", len(files))
	}
}

func TestOwnedWorkerKeepsExitCodeAndStreams(t *testing.T) {
	t.Parallel()
	cmd := exec.Command("/bin/sh", "-c", `cat; echo problem >&2; exit 7`)
	var stdout, stderr strings.Builder
	cmd.Stdin, cmd.Stdout, cmd.Stderr = strings.NewReader("input"), &stdout, &stderr
	release, err := WrapOwned(cmd)
	if err != nil {
		t.Fatal(err)
	}
	defer release()
	var exit *exec.ExitError
	if err := cmd.Run(); !errors.As(err, &exit) || exit.ExitCode() != 7 {
		t.Fatalf("exit %v", err)
	}
	if stdout.String() != "input" || stderr.String() != "problem\n" {
		t.Fatalf("stdout %q stderr %q", &stdout, &stderr)
	}
}

func TestOwnedWorkerEndsWithReleaseOrCancel(t *testing.T) {
	t.Parallel()
	for _, how := range []string{"release", "cancel"} {
		ctx, cancel := context.WithCancel(t.Context())
		defer cancel()
		cmd := exec.CommandContext(ctx, "/bin/sh", "-c", "echo $$; exec sleep 60")
		out, err := cmd.StdoutPipe()
		if err != nil {
			t.Fatal(err)
		}
		release, err := WrapOwned(cmd)
		if err != nil {
			t.Fatal(err)
		}
		defer release()
		if err := cmd.Start(); err != nil {
			t.Fatal(err)
		}
		line := make([]byte, 32)
		n, err := out.Read(line)
		if err != nil {
			t.Fatal(err)
		}
		pid, err := strconv.Atoi(strings.TrimSpace(string(line[:n])))
		if err != nil {
			t.Fatal(err)
		}
		worker, ok, err := ReferenceOf(pid)
		if err != nil || !ok {
			t.Fatal(ok, err)
		}
		if how == "release" {
			release()
		} else {
			cancel()
		}
		_, _ = io.Copy(io.Discard, out)
		if err := cmd.Wait(); err == nil {
			t.Errorf("%s: a stopped worker reported success", how)
		}
		waitGoneRefs(t, worker)
	}
}

// The worker belongs to the process, not to the thread that started it.
func TestOwnedWorkerSurvivesEndOfStartingThread(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	cmd := roleCommand("worker", dir)
	release, err := WrapOwned(cmd)
	if err != nil {
		t.Fatal(err)
	}
	started := make(chan error)
	go func() {
		runtime.LockOSThread() // never unlocked: the thread ends with the goroutine
		started <- cmd.Start()
	}()
	if err := <-started; err != nil {
		t.Fatal(err)
	}
	roleRecord(dir, "supervisor", cmd.Process.Pid)
	t.Cleanup(func() { release(); _ = cmd.Wait() })
	tree := readTree(t, dir)
	time.Sleep(300 * time.Millisecond)
	wantRunning(t, tree.all()...)
	if left, err := StopOwned(tree.supervisor, StopOptions{}); err != nil {
		t.Fatalf("left %+v: %v", left, err)
	}
}

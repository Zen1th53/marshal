//go:build external && unix

package memory

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"strconv"
	"syscall"
	"testing"
)

// Run only the named test in a fresh copy of this test binary.
func child(t *testing.T, dir, step string) *exec.Cmd {
	t.Helper()
	program := must[string](t)(os.Executable())
	cmd := exec.Command(program, "-test.run=^"+t.Name()+"$")
	cmd.Env = append(os.Environ(), "MEMORY_TEST_DIR="+dir, "MEMORY_TEST_STEP="+step)
	return cmd
}

func TestKilledWriter(t *testing.T) {
	if dir := os.Getenv("MEMORY_TEST_DIR"); dir != "" {
		cut := must[int](t)(strconv.Atoi(os.Getenv("MEMORY_TEST_STEP")))
		writeSequence(t, dir, cut, func() {
			t.Fatal(syscall.Kill(os.Getpid(), syscall.SIGKILL))
		})
		return
	}
	for cut := 1; cut <= 32; cut++ {
		dir := t.TempDir()
		out, err := child(t, dir, strconv.Itoa(cut)).CombinedOutput()
		var exit *exec.ExitError
		if !errors.As(err, &exit) || exit.Sys().(syscall.WaitStatus).Signal() != syscall.SIGKILL {
			t.Fatalf("stop %d: %v %s", cut, err, out)
		}
		checkRestart(t, dir, cut)
	}
}

func TestTwoWriters(t *testing.T) {
	if dir := os.Getenv("MEMORY_TEST_DIR"); dir != "" {
		h := New()
		h.Connect(Needs{Store: diskStore(dir, nil), Lock: func() (func(), error) {
			f, err := os.Open(dir)
			if err != nil {
				return nil, err
			}
			if err := syscall.Flock(int(f.Fd()), syscall.LOCK_EX); err != nil {
				f.Close()
				return nil, err
			}
			return func() { f.Close() }, nil
		}})
		for i := range 25 {
			if err := h.Tell("", fmt.Sprint(os.Getenv("MEMORY_TEST_STEP"), i), false); err != nil {
				t.Fatal(err)
			}
			must[Memory](t)(h.Propose(Text{fmt.Sprint("Note ", i), "local", Fact}, Agent, ""))
		}
		return
	}
	dir := t.TempDir()
	a, b := child(t, dir, "a"), child(t, dir, "b")
	if err := a.Start(); err != nil {
		t.Fatal(err)
	}
	out, err := b.CombinedOutput()
	if first := a.Wait(); first != nil || err != nil {
		t.Fatal(first, err, string(out))
	}
	h := openMemory(diskStore(dir, nil))
	if len(must[[]Hidden](t)(h.NotTold())) != 50 || len(must[[]Candidate](t)(h.Waiting())) != 25 {
		t.Fatal("lost choices or duplicate proposals")
	}
}

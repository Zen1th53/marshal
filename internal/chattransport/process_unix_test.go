//go:build linux || darwin

package chattransport

import (
	"errors"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/Zen1th53/marshal/internal/processgroup"
)

const processTestRole = "__test_provider_role"

// The test binary plays a provider that leaves a tool behind.
func init() {
	if len(os.Args) != 4 || os.Args[1] != processTestRole {
		return
	}
	switch os.Args[2] {
	case "tool":
		time.Sleep(2 * time.Minute)
	case "leaver":
		tool := exec.Command(os.Args[0], processTestRole, "tool", os.Args[3])
		tool.Stdout, tool.Stderr = os.Stdout, os.Stderr // holds both open
		tool.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
		if err := tool.Start(); err != nil {
			os.Exit(70)
		}
		_ = os.WriteFile(filepath.Join(os.Args[3], "tool"), []byte(strconv.Itoa(tool.Process.Pid)), 0600)
		_, _ = os.Stdout.WriteString("last words\n")
	}
	os.Exit(0)
}

func startProcess(t *testing.T, dir string, args ...string) Process {
	t.Helper()
	p, err := ExecRunner{}.Start(t.Context(), args[0], dir, args[1:], os.Environ())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = p.Kill(); _ = p.Wait() })
	return p
}

func within(t *testing.T, limit time.Duration, what string, do func()) {
	t.Helper()
	done := make(chan struct{})
	go func() { defer close(done); do() }()
	select {
	case <-done:
	case <-time.After(limit):
		t.Fatalf("%s did not finish within %s", what, limit)
	}
}

// The end of a provider must be seen although a tool in another session still
// holds its output open.
func TestProviderEndIsSeenDespiteHeldOutput(t *testing.T) {
	dir := t.TempDir()
	p := startProcess(t, dir, os.Args[0], processTestRole, "leaver", dir)
	within(t, 15*time.Second, "the output", func() {
		out, err := io.ReadAll(p.Stdout())
		if err != nil || string(out) != "last words\n" {
			t.Errorf("%q, %v", out, err)
		}
	})
	if err := p.Wait(); err != nil {
		t.Errorf("a provider that ended well reports %v", err)
	}
	// Linux has ended the tool with the provider. macOS leaves the tools of a
	// provider that ended by itself, so this test ends its own.
	if runtime.GOOS != "darwin" {
		return
	}
	raw, err := os.ReadFile(filepath.Join(dir, "tool"))
	if err != nil {
		t.Fatal(err)
	}
	pid, _ := strconv.Atoi(string(raw))
	if ref, alive, _ := processgroup.ReferenceOf(pid); alive {
		_, _ = processgroup.StopOwned(ref, processgroup.StopOptions{Grace: time.Second})
	}
}

// Wait does not take away what was written before the end, however late it is
// read.
func TestWaitKeepsTheOutput(t *testing.T) {
	// The process ends before anyone reads, so all of it has to fit into the
	// pipe. Linux gives a user who has many of them pipes of one page only.
	p := startProcess(t, t.TempDir(), "/bin/sh", "-c", `i=0; while [ $i -lt 200 ]; do echo "output line $i"; i=$((i+1)); done; echo why >&2; exit 3`)
	err := p.Wait()
	var exit *exec.ExitError
	if !errors.As(err, &exit) || exit.ExitCode() != 3 || !strings.HasSuffix(err.Error(), ": why") {
		t.Fatalf("exit: %v", err)
	}
	time.Sleep(2 * outputQuiet)
	var out strings.Builder
	small := make([]byte, 1000)
	for {
		n, err := p.Stdout().Read(small)
		out.Write(small[:n])
		if err == io.EOF {
			break
		}
		if err != nil {
			t.Fatal(err)
		}
		time.Sleep(outputQuiet + 50*time.Millisecond) // a reader slower than the quiet period
	}
	if got := out.String(); strings.Count(got, "\n") != 200 || !strings.HasSuffix(got, "output line 199\n") {
		t.Errorf("%d lines, end %q", strings.Count(got, "\n"), got[max(0, len(got)-40):])
	}
	if n, err := p.Stdout().Read(small); n != 0 || err != io.EOF {
		t.Errorf("after the end: %d, %v", n, err)
	}
}

// A reader that is far behind still gets everything that was written before the
// end, and only a tool that keeps writing is cut off.
func TestLateReaderGetsTheWholeOutput(t *testing.T) {
	open := func() (*processOutput, *os.File) {
		r, w, err := os.Pipe()
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = r.Close(); _ = w.Close() }) // the tool holds it until then
		o := &processOutput{file: r}
		o.finish()
		long := time.Now().Add(-2 * outputSettle)
		o.ended.Store(&long)
		time.Sleep(outputQuiet + 20*time.Millisecond)
		return o, w
	}
	o, w := open()
	// Written before the first read, so it has to fit into a pipe of one page.
	text := strings.Repeat("0123456789abcde\n", 250)
	if _, err := w.WriteString(text); err != nil {
		t.Fatal(err)
	}
	var got strings.Builder
	small := make([]byte, 250)
	for {
		n, err := o.Read(small)
		got.Write(small[:n])
		if err == io.EOF {
			break
		}
		if err != nil {
			t.Fatal(err)
		}
		time.Sleep(outputRest + 10*time.Millisecond) // the time runs out between two reads
	}
	if got.String() != text {
		t.Errorf("%d of %d bytes", got.Len(), len(text))
	}

	o, w = open()
	go func() {
		for {
			if _, err := w.WriteString(text); err != nil {
				return
			}
		}
	}()
	within(t, 20*time.Second, "the output of a tool that never stops", func() {
		if n, err := io.Copy(io.Discard, o); err != nil || n < outputLate {
			t.Errorf("%d bytes, %v", n, err)
		}
	})
}

// A provider that ignores the end of its input and SIGTERM still ends, with its
// tools, however often and from wherever it is stopped.
func TestHungProviderIsStopped(t *testing.T) {
	p := startProcess(t, t.TempDir(), "/bin/sh", "-c", `trap '' TERM; sleep 120 & echo ready; while :; do sleep 1; done`)
	line := make([]byte, 6)
	if _, err := io.ReadFull(p.Stdout(), line); err != nil || string(line) != "ready\n" {
		t.Fatalf("%q, %v", line, err)
	}
	// Seen from outside a sandbox: the provider and its tool.
	supervisor, alive, err := processgroup.ReferenceOf(p.(*execProcess).session.PID())
	if err != nil || !alive {
		t.Fatalf("supervisor: %v", err)
	}
	below, err := processgroup.Descendants(supervisor)
	if err != nil || len(below) < 2 {
		t.Fatalf("below the supervisor: %+v, %v", below, err)
	}
	begun := time.Now()
	for range 5 {
		_ = p.Stdin().Close()
		if err := p.Kill(); err != nil {
			t.Fatal(err)
		}
	}
	if took := time.Since(begun); took > 200*time.Millisecond {
		t.Errorf("Kill kept its caller for %s", took)
	}
	within(t, 10*time.Second, "the stop", func() {
		if err := p.Wait(); err == nil {
			t.Error("a stopped provider reports success")
		}
		if out, err := io.ReadAll(p.Stdout()); err != nil {
			t.Errorf("%q, %v", out, err)
		}
	})
	if left, err := processgroup.RunningOf(processgroup.ChildRecord{Supervisor: supervisor, Below: below}); err != nil || len(left) != 0 {
		t.Errorf("still running: %+v (%v)", left, err)
	}
	if err := errors.Join(p.Kill(), p.Kill()); err != nil {
		t.Errorf("Kill after the end: %v", err)
	}
}

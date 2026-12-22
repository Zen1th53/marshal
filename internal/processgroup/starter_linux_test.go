//go:build linux

package processgroup

import (
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"
)

const starterChildren = 40

// churnThreads makes the Go runtime end n threads and returns those that ended.
func churnThreads(t *testing.T, n int) int {
	t.Helper()
	var in, out sync.WaitGroup
	gate := make(chan struct{})
	var mu sync.Mutex
	threads := map[int]bool{}
	in.Add(n)
	out.Add(n)
	for range n {
		go func() {
			defer out.Done()
			runtime.LockOSThread() // never unlocked: the thread ends with the goroutine
			mu.Lock()
			threads[syscall.Gettid()] = true
			mu.Unlock()
			in.Done()
			<-gate
		}()
	}
	in.Wait()
	close(gate)
	out.Wait()
	time.Sleep(500 * time.Millisecond)
	gone := 0
	for thread := range threads {
		if _, err := os.Stat("/proc/self/task/" + strconv.Itoa(thread)); err != nil {
			gone++
		}
	}
	return gone
}

// ownersOf counts how many of the given children each thread has started.
func ownersOf(t *testing.T, children []int) map[string]int {
	t.Helper()
	wanted := map[string]bool{}
	for _, pid := range children {
		wanted[strconv.Itoa(pid)] = true
	}
	files, _ := filepath.Glob("/proc/self/task/*/children")
	owners := map[string]int{}
	for _, file := range files {
		data, _ := os.ReadFile(file)
		for _, pid := range strings.Fields(string(data)) {
			if wanted[pid] {
				owners[filepath.Base(filepath.Dir(file))]++
			}
		}
	}
	return owners
}

// Children with a parent-death signal, as every sandbox sets it, end with the
// thread that started them. Each one here is launched from a thread that ends.
func TestStarterThreadOutlivesItsCallers(t *testing.T) {
	launch := func(start func(*exec.Cmd) error) []*exec.Cmd {
		children := make([]*exec.Cmd, starterChildren)
		var launched sync.WaitGroup
		for i := range children {
			cmd := exec.Command("/bin/sleep", "120")
			cmd.SysProcAttr = &syscall.SysProcAttr{Pdeathsig: syscall.SIGKILL}
			children[i] = cmd
			launched.Go(func() {
				runtime.LockOSThread()
				if err := start(cmd); err != nil {
					t.Error(err)
				}
			})
		}
		launched.Wait()
		t.Cleanup(func() {
			for _, cmd := range children {
				if cmd.Process != nil {
					_ = cmd.Process.Kill()
					_ = cmd.Wait()
				}
			}
		})
		return children
	}
	alive := func(children []*exec.Cmd) (n int) {
		for _, cmd := range children {
			if ref, err := Identify(cmd); err == nil && ref.PID > 0 {
				n++
			}
		}
		return n
	}
	kept := launch(Start)
	lost := launch((*exec.Cmd).Start)
	if t.Failed() {
		t.FailNow()
	}
	if gone := churnThreads(t, 128); gone < 64 {
		t.Fatalf("only %d threads ended; the test proves nothing", gone)
	}
	if n := alive(kept); n != starterChildren {
		t.Errorf("%d of %d children survived the end of their callers' threads", n, starterChildren)
	}
	pids := make([]int, len(kept))
	for i, cmd := range kept {
		pids[i] = cmd.Process.Pid
	}
	if owners := ownersOf(t, pids); len(owners) != 1 {
		t.Errorf("children were started by %d threads: %v", len(owners), owners)
	}
	// Without the starter the same launch loses children, or this test could
	// not notice a broken starter.
	if n := alive(lost); n == starterChildren {
		t.Error("the end of a thread stopped no directly started child; the test proves nothing")
	}
}

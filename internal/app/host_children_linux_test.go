//go:build linux

package app

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/Zen1th53/marshal/internal/marshal"
	"github.com/Zen1th53/marshal/internal/marshal/driver"
	"github.com/Zen1th53/marshal/internal/processgroup"
	"github.com/Zen1th53/marshal/internal/workerlaunch"
	"github.com/Zen1th53/marshal/internal/workerterminal"
)

type childrenTestBoard struct{ done chan struct{} }

func (childrenTestBoard) Link() (string, error) { return "", nil }
func (childrenTestBoard) LinkReused() bool      { return false }
func (childrenTestBoard) CommandFailure(*CommandFailureUpdate) CommandFailureState {
	return CommandFailureState{}
}
func (b childrenTestBoard) Done() <-chan struct{} { return b.done }
func (childrenTestBoard) Close()                  {}

// A restart with other provider homes replaces the process as soon as the host
// has returned. Every worker and its tools must have ended by then: replacing
// the process would otherwise cut their lifelines and output.
func TestServeHostReturnsAfterEveryChildEnded(t *testing.T) {
	home, err := os.MkdirTemp("", "hc-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(home) })
	t.Setenv("HOME", home)
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	root := diffTestRepo(t)
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()

	var refs []processgroup.Reference
	launch := func(host *ExecutionHost, name string) (driver.Native, *driver.Handle, error) {
		dir := t.TempDir()
		native := driver.Native{Provider: "fake", Binary: "/bin/sh", Parse: func([]byte) []marshal.CommandRecord { return nil }, Args: func(driver.Request) []string {
			return []string{"-c", `sleep 120 & setsid sleep 120 & echo ready > ready; wait`}
		}}
		var supervisor processgroup.Reference
		launchCtx := workerterminal.WithLifecycle(host.nativeTransport.ctx, func(ref processgroup.Reference) error { supervisor = ref; return nil })
		h, err := native.Launch(launchCtx, driver.Request{RunID: "run", Task: marshal.Task{PlanTaskID: name, BaseCommit: "base", Worker: "fake"}, Worktree: dir, Brief: "write"})
		if err != nil {
			return native, nil, err
		}
		for deadline := time.Now().Add(20 * time.Second); ; time.Sleep(10 * time.Millisecond) {
			// Seen from outside a sandbox: the worker and its two tools.
			below, err := processgroup.Descendants(supervisor)
			if _, ready := os.Stat(filepath.Join(dir, "ready")); err == nil && ready == nil && len(below) >= 3 {
				refs = append(append(refs, supervisor), below...)
				break
			}
			if time.Now().After(deadline) {
				return native, nil, fmt.Errorf("%s has %d processes (%v)", name, len(below), err)
			}
		}
		return native, h, nil
	}
	wait := func(ctx context.Context) error { <-ctx.Done(); return nil }
	err = ServeHost(ctx, root, HostAdapters{
		StartBoard: func(_ context.Context, _ *Runtime, host *ExecutionHost) (HostBoard, error) {
			_, window, err := launch(host, "window")
			if err != nil {
				return nil, err
			}
			native, task, err := launch(host, "task")
			if err != nil {
				return nil, err
			}
			monitor := make(chan struct{})
			close(monitor)
			n := host.nativeTransport
			n.mu.Lock()
			n.windows[window] = struct{}{}
			n.tasks["task"] = &nativeTask{view: NativeTaskView{Handle: task, Driver: native}, cancel: func() {}, monitorDone: monitor}
			n.mu.Unlock()
			time.AfterFunc(100*time.Millisecond, cancel)
			return childrenTestBoard{make(chan struct{})}, nil
		},
		ServeRuntime: func(ctx context.Context, _ *Runtime, _ string) error { return wait(ctx) },
		ServeOperator: func(ctx context.Context, _ *Runtime, _ *ExecutionHost, _ *workerlaunch.Credential, _ HostBoard, _ string) error {
			return wait(ctx)
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(refs) < 8 {
		t.Fatalf("recorded only %d processes", len(refs))
	}
	for _, ref := range refs {
		if alive, err := processgroup.RunningReference(ref); err != nil || alive {
			t.Errorf("process %+v still runs after the host returned (%v)", ref, err)
		}
	}
}

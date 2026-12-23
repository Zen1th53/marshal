package app

import (
	"context"
	"testing"
	"time"

	"github.com/Zen1th53/marshal/internal/workerlaunch"
)

// Work that a restart cut off may go on at once, so the machine is being
// watched before anything is recovered. The test holds the recovery at its
// door and looks whether the watch runs.
func TestMachineIsWatchedBeforeRecoveryStarts(t *testing.T) {
	hostTestHome(t)
	root := diffTestRepo(t)
	for range 20 {
		if watchedBeforeRecovery(t, root) {
			return
		}
	}
	t.Fatal("the recovery was never met before it started")
}

// watchedBeforeRecovery starts a host once. It reports false when the recovery
// had begun before the test could hold it.
func watchedBeforeRecovery(t *testing.T, root string) bool {
	t.Helper()
	ctx, cancel := context.WithCancel(t.Context())
	done := make(chan error, 1)
	wait := func(ctx context.Context) error { <-ctx.Done(); return nil }
	go func() {
		done <- ServeHost(ctx, root, HostAdapters{
			StartBoard: func(context.Context, *Runtime, *ExecutionHost) (HostBoard, error) {
				return &lifetimeTestBoard{done: make(chan struct{}), told: new([]string)}, nil
			},
			ServeRuntime: func(ctx context.Context, _ *Runtime, _ string) error { return wait(ctx) },
			ServeOperator: func(ctx context.Context, _ *Runtime, _ *ExecutionHost, _ *workerlaunch.Credential, _ HostBoard, _ string) error {
				return wait(ctx)
			},
		})
	}()
	defer func() {
		cancel()
		if err := <-done; err != nil {
			t.Errorf("the host ended with %v", err)
		}
	}()
	var host *ExecutionHost
	for deadline := time.Now().Add(time.Minute); host == nil; {
		hostParts.Range(func(key, _ any) bool {
			if h := key.(*ExecutionHost); h.runtime.ProjectRoot() == root {
				host = h
			}
			return host == nil
		})
		if host == nil && time.Now().After(deadline) {
			t.Fatal("the host does not start")
		}
	}
	host.mu.Lock() // StartRecovery needs it
	defer host.mu.Unlock()
	if host.recovery != nil {
		return false
	}
	for deadline := time.Now().Add(10 * time.Second); host.runtime.pollingService.Load() == nil; time.Sleep(time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatal("the recovery starts before the machine is watched")
		}
	}
	return true
}

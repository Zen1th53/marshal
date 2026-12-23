//go:build linux || darwin

package driver

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"syscall"
	"testing"
	"time"

	"github.com/Zen1th53/marshal/internal/marshal"
	"github.com/Zen1th53/marshal/internal/processgroup"
	"github.com/Zen1th53/marshal/internal/workerterminal"
)

const lifelineRole = "__test_lifeline_role"

// The test binary plays Marshal, the worker and the worker's tools.
func init() {
	if len(os.Args) < 4 || os.Args[1] != lifelineRole {
		return
	}
	dir := os.Args[3]
	switch os.Args[2] {
	case "tool":
		time.Sleep(2 * time.Minute)
	case "worker":
		for _, attr := range []*syscall.SysProcAttr{nil, {Setsid: true}} {
			cmd := exec.Command(os.Args[0], lifelineRole, "tool", dir)
			cmd.SysProcAttr = attr
			lifelineMust(cmd.Start())
		}
		null, err := os.Stat(os.DevNull)
		lifelineMust(err)
		stdin, err := os.Stdin.Stat()
		lifelineMust(err)
		lifelineMust(os.WriteFile(filepath.Join(dir, "stdin"), []byte(fmt.Sprint(os.SameFile(null, stdin))), 0600))
		time.Sleep(2 * time.Minute)
	case "host": // host <dir> <path>: a Marshal process that will be killed
		_, err := launchLifelineWorker(context.Background(), dir, os.Args[4])
		lifelineMust(err)
		time.Sleep(2 * time.Minute)
	}
	os.Exit(0)
}

func lifelineMust(err error) {
	if err != nil {
		println(err.Error())
		os.Exit(70)
	}
}

func writeLifelineRef(dir, name string, ref processgroup.Reference) error {
	raw, err := json.Marshal(ref)
	if err != nil {
		return err
	}
	path := filepath.Join(dir, name)
	if err := os.WriteFile(path+".tmp", raw, 0600); err != nil {
		return err
	}
	return os.Rename(path+".tmp", path)
}

var lifelinePaths = []string{"task", "held", "session"}

// launchLifelineWorker starts the fake worker through one of the driver's
// launch paths. The supervisor's identity comes from the lifecycle observer,
// as it does for the Board.
func launchLifelineWorker(ctx context.Context, dir, path string) (*Handle, error) {
	ctx = workerterminal.WithLifecycle(ctx, func(ref processgroup.Reference) error {
		return writeLifelineRef(dir, "supervisor", ref)
	})
	args := []string{lifelineRole, "worker", dir}
	native := Native{Provider: "fake", Binary: os.Args[0], Parse: parseNone, Args: func(Request) []string { return args }}
	request := Request{RunID: "run", Task: marshal.Task{PlanTaskID: "a", BaseCommit: "base", Worker: "fake"}, Worktree: dir, Brief: "write"}
	switch path {
	case "held":
		start, err := native.LaunchHeld(ctx, request, "lifeline-key")
		if err != nil {
			return nil, err
		}
		return start.Release()
	case "session":
		return LaunchSession(ctx, "fake", os.Args[0], dir, args, nil)
	default:
		return native.Launch(ctx, request)
	}
}

func eachLifelinePath(t *testing.T, test func(t *testing.T, path string)) {
	for _, path := range lifelinePaths {
		t.Run(path, func(t *testing.T) {
			t.Parallel()
			if path == "held" && !governedHoldAvailable() {
				t.Skip("held launch needs Linux and the default edition")
			}
			test(t, path)
		})
	}
}

// lifelineTree waits for the worker with its two tools and returns the
// supervisor followed by everything below it, seen from outside a sandbox. It
// makes sure that nothing of it outlives the test.
func lifelineTree(t *testing.T, dir string) []processgroup.Reference {
	t.Helper()
	for deadline := time.Now().Add(20 * time.Second); ; time.Sleep(10 * time.Millisecond) {
		if raw, err := os.ReadFile(filepath.Join(dir, "stdin")); err == nil && len(raw) > 0 {
			if string(raw) != "true" {
				t.Error("worker input is not the null device")
			}
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("the worker never started")
		}
	}
	raw, err := os.ReadFile(filepath.Join(dir, "supervisor"))
	if err != nil {
		t.Fatal(err)
	}
	var supervisor processgroup.Reference
	if err := json.Unmarshal(raw, &supervisor); err != nil || supervisor.Start == "" {
		t.Fatalf("supervisor has no identity: %s (%v)", raw, err)
	}
	below, err := processgroup.Descendants(supervisor)
	tree := append([]processgroup.Reference{supervisor}, below...)
	t.Cleanup(func() {
		_, _ = processgroup.StopOwned(supervisor, processgroup.StopOptions{Known: tree, Grace: 50 * time.Millisecond})
	})
	if err != nil || len(below) < 3 {
		t.Fatalf("worker and two tools expected, found %+v (%v)", below, err)
	}
	return tree
}

func lifelineAlive(t *testing.T, tree []processgroup.Reference) []processgroup.Reference {
	t.Helper()
	var alive []processgroup.Reference
	for _, ref := range tree {
		running, err := processgroup.RunningReference(ref)
		if err != nil {
			t.Fatal(err)
		}
		if running {
			alive = append(alive, ref)
		}
	}
	return alive
}

func waitLifelineGone(t *testing.T, tree []processgroup.Reference) {
	t.Helper()
	for deadline := time.Now().Add(10 * time.Second); ; time.Sleep(10 * time.Millisecond) {
		alive := lifelineAlive(t, tree)
		if len(alive) == 0 {
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("still running: %v", alive)
		}
	}
}

func startLifelineHost(t *testing.T, path string) (*exec.Cmd, []processgroup.Reference) {
	t.Helper()
	dir := t.TempDir()
	host := exec.Command(os.Args[0], lifelineRole, "host", dir, path)
	host.Stderr = os.Stderr
	if err := host.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = host.Process.Kill(); _ = host.Wait() })
	return host, lifelineTree(t, dir)
}

func TestWorkerEndsWithKilledMarshal(t *testing.T) {
	eachLifelinePath(t, func(t *testing.T, path string) {
		host, tree := startLifelineHost(t, path)
		if err := host.Process.Kill(); err != nil {
			t.Fatal(err)
		}
		_ = host.Wait()
		waitLifelineGone(t, tree)
	})
}

// With its supervisor killed as well nobody cleans up. Identities recorded
// earlier still lead to everything that is left.
func TestRecordedIdentitiesFindWhatACrashLeft(t *testing.T) {
	eachLifelinePath(t, func(t *testing.T, path string) {
		host, tree := startLifelineHost(t, path)
		if err := syscall.Kill(tree[0].PID, syscall.SIGKILL); err != nil {
			t.Fatal(err)
		}
		_ = host.Process.Kill()
		_ = host.Wait()
		// A Linux sandbox may already have ended with its supervisor.
		if runtime.GOOS == "darwin" && len(lifelineAlive(t, tree)) == 0 {
			t.Fatal("nothing was left to find")
		}
		if left, err := processgroup.StopOwned(tree[0], processgroup.StopOptions{Known: tree}); err != nil {
			t.Fatalf("left %+v: %v", left, err)
		}
		waitLifelineGone(t, tree)
	})
}

// Cancel returns only when everything has ended, also when the supervisor no
// longer reacts. A running worker is not tied to garbage collection.
func TestCancelLeavesNothing(t *testing.T) {
	for name, hung := range map[string]bool{"stop": false, "hung supervisor": true} {
		t.Run(name, func(t *testing.T) {
			eachLifelinePath(t, func(t *testing.T, path string) {
				dir := t.TempDir()
				h, err := launchLifelineWorker(t.Context(), dir, path)
				if err != nil {
					t.Fatal(err)
				}
				tree := lifelineTree(t, dir)
				runtime.GC()
				runtime.GC()
				time.Sleep(100 * time.Millisecond)
				if alive := lifelineAlive(t, tree); len(alive) != len(tree) {
					t.Fatalf("only %v still run", alive)
				}
				if hung {
					if err := syscall.Kill(tree[0].PID, syscall.SIGSTOP); err != nil {
						t.Fatal(err)
					}
				}
				_ = (Native{}).Cancel(h)
				if alive := lifelineAlive(t, tree); len(alive) != 0 {
					t.Fatalf("still running after Cancel: %v", alive)
				}
			})
		})
	}
}

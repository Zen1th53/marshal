//go:build linux || darwin

package worker

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"syscall"
	"testing"
	"time"

	"github.com/Zen1th53/marshal/internal/adapter"
	"github.com/Zen1th53/marshal/internal/processgroup"
	"github.com/Zen1th53/marshal/internal/workerterminal"
)

const lifelineRole = "__test_manager_lifeline"

// The test binary plays Marshal, the worker and the worker's tools.
func init() {
	if len(os.Args) < 4 || os.Args[1] != lifelineRole {
		return
	}
	dir := os.Args[3]
	switch os.Args[2] {
	case "tool":
		time.Sleep(2 * time.Minute)
	case "worker", "finishing-worker":
		for name, attr := range map[string]*syscall.SysProcAttr{"tool": nil, "session-tool": {Setsid: true}} {
			cmd := exec.Command(os.Args[0], lifelineRole, "tool", dir)
			cmd.SysProcAttr, cmd.Stdout = attr, os.Stdout
			lifelineMust(cmd.Start())
			lifelineRecord(dir, name, cmd.Process.Pid)
		}
		lifelineRecord(dir, "worker", os.Getpid())
		if os.Args[2] == "worker" {
			time.Sleep(2 * time.Minute)
		}
		_, _ = os.Stdout.WriteString("finished")
	case "host": // host <dir> <path>: a Marshal process that will be killed
		_, err := runLifelineWorker(context.Background(), dir, os.Args[4], "worker", time.Second)
		lifelineMust(err)
	}
	os.Exit(0)
}

func lifelineMust(err error) {
	if err != nil {
		println(err.Error())
		os.Exit(70)
	}
}

func lifelineRecord(dir, name string, pid int) {
	ref, ok, err := processgroup.ReferenceOf(pid)
	lifelineMust(err)
	if !ok {
		lifelineMust(errors.New(name + " exited before it was recorded"))
	}
	lifelineMust(writeLifelineRef(dir, name, ref))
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

func runLifelineWorker(ctx context.Context, dir, path, role string, grace time.Duration) (adapter.ProcessResult, error) {
	observe := func(ref processgroup.Reference) error { return writeLifelineRef(dir, "supervisor", ref) }
	if path == "held" {
		ctx, _ = heldLifelineContext(ctx, observe)
	} else {
		ctx = workerterminal.WithLifecycle(ctx, observe)
	}
	return New(0, grace, 4096).Run(ctx, adapter.Command{Path: os.Args[0], Args: []string{lifelineRole, role, dir}, Dir: dir})
}

func lifelineTree(t *testing.T, dir string) map[string]processgroup.Reference {
	t.Helper()
	tree := map[string]processgroup.Reference{}
	var refs []processgroup.Reference
	for _, name := range []string{"supervisor", "tool", "session-tool", "worker"} {
		for deadline := time.Now().Add(20 * time.Second); ; time.Sleep(10 * time.Millisecond) {
			raw, err := os.ReadFile(filepath.Join(dir, name))
			if err == nil {
				var ref processgroup.Reference
				if err := json.Unmarshal(raw, &ref); err != nil || ref.Start == "" {
					t.Fatalf("%s has no identity: %s (%v)", name, raw, err)
				}
				tree[name], refs = ref, append(refs, ref)
				break
			}
			if time.Now().After(deadline) {
				t.Fatalf("%s never started", name)
			}
		}
	}
	t.Cleanup(func() {
		_, _ = processgroup.StopOwned(tree["supervisor"], processgroup.StopOptions{Known: refs, Grace: 50 * time.Millisecond})
	})
	return tree
}

func waitLifelineGone(t *testing.T, tree map[string]processgroup.Reference, limit time.Duration) {
	t.Helper()
	for deadline := time.Now().Add(limit); ; time.Sleep(10 * time.Millisecond) {
		var alive []string
		for name, ref := range tree {
			running, err := processgroup.RunningReference(ref)
			if err != nil {
				t.Fatal(err)
			}
			if running {
				alive = append(alive, name)
			}
		}
		if len(alive) == 0 {
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("still running: %v", alive)
		}
	}
}

func eachLifelinePath(t *testing.T, test func(t *testing.T, path string)) {
	for _, path := range []string{"plain", "held"} {
		t.Run(path, func(t *testing.T) {
			t.Parallel()
			if _, available := heldLifelineContext(t.Context(), nil); path == "held" && !available {
				t.Skip("held start needs Linux and the default edition")
			}
			test(t, path)
		})
	}
}

func TestManagerWorkerEndsWithKilledMarshal(t *testing.T) {
	eachLifelinePath(t, func(t *testing.T, path string) {
		dir := t.TempDir()
		host := exec.Command(os.Args[0], lifelineRole, "host", dir, path)
		host.Stderr = os.Stderr
		if err := host.Start(); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = host.Process.Kill(); _ = host.Wait() })
		tree := lifelineTree(t, dir)
		if err := host.Process.Kill(); err != nil {
			t.Fatal(err)
		}
		_ = host.Wait()
		waitLifelineGone(t, tree, 10*time.Second)
	})
}

// A normal stop, one whose grace period is too short and one with a supervisor
// that no longer reacts all end the whole worker before Run returns.
func TestManagerCancelLeavesNothing(t *testing.T) {
	for name, grace := range map[string]time.Duration{"stop": 5 * time.Second, "short grace": time.Nanosecond, "hung supervisor": 50 * time.Millisecond} {
		t.Run(name, func(t *testing.T) {
			eachLifelinePath(t, func(t *testing.T, path string) {
				dir := t.TempDir()
				ctx, cancel := context.WithCancel(t.Context())
				defer cancel()
				type outcome struct {
					result adapter.ProcessResult
					err    error
				}
				done := make(chan outcome, 1)
				go func() {
					result, err := runLifelineWorker(ctx, dir, path, "worker", grace)
					done <- outcome{result, err}
				}()
				tree := lifelineTree(t, dir)
				if name == "hung supervisor" {
					if err := syscall.Kill(tree["supervisor"].PID, syscall.SIGSTOP); err != nil {
						t.Fatal(err)
					}
				}
				cancel()
				select {
				case got := <-done:
					if got.err != nil || !got.result.Cancelled {
						t.Fatalf("%+v, %v", got.result, got.err)
					}
				case <-time.After(10 * time.Second):
					t.Fatal("Run did not return")
				}
				waitLifelineGone(t, tree, 2*time.Second)
			})
		})
	}
}

// A tool that keeps the output open must not turn a finished worker into a
// failure or keep Run waiting.
func TestManagerResultSurvivesToolHoldingOutput(t *testing.T) {
	dir := t.TempDir()
	started := time.Now()
	result, err := runLifelineWorker(t.Context(), dir, "plain", "finishing-worker", time.Second)
	lifelineTree(t, dir)
	if err != nil || result.ExitCode != 0 || string(result.Stdout) != "finished" {
		t.Fatalf("%+v, %v", result, err)
	}
	if took := time.Since(started); took > 20*time.Second {
		t.Fatalf("Run waited %s for the tool", took)
	}
}

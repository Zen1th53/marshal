//go:build linux || darwin

package app

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/Zen1th53/marshal/internal/adapter"
	"github.com/Zen1th53/marshal/internal/marshal"
	"github.com/Zen1th53/marshal/internal/marshal/driver"
	"github.com/Zen1th53/marshal/internal/project"
	"github.com/Zen1th53/marshal/internal/statepath"
	"github.com/Zen1th53/marshal/internal/worker"
	"github.com/Zen1th53/marshal/internal/workerlog"
)

const (
	syntheticMail  = "synthetic.person@example.com"
	syntheticToken = "ghp_a1B2a1B2a1B2a1B2a1B2a1B2a1B2a1B2a1B2"
)

func stateRoot(t *testing.T) string {
	t.Helper()
	root := resolvedTempDir(t)
	if err := os.MkdirAll(statepath.Path(root), 0o700); err != nil {
		t.Fatal(err)
	}
	return root
}

// The owner's views are told when a worker starts and ends, and what it
// printed is kept as evidence of its attempt, masked.
func TestWorkerIsObservedAndItsOutputKept(t *testing.T) {
	for name, tc := range map[string]struct {
		script, state string
		stop          bool
	}{
		"finished": {script: "echo 'synthetic result for " + syntheticMail + "'; echo 'synthetic note' >&2", state: "exited"},
		"failed":   {script: "echo 'synthetic result for " + syntheticMail + "'; echo 'synthetic note' >&2; exit 3", state: "failed"},
		"stopped":  {script: "echo 'synthetic result for " + syntheticMail + "'; echo 'synthetic note' >&2; sleep 60", stop: true},
	} {
		t.Run(name, func(t *testing.T) {
			root := stateRoot(t)
			n := newHostNativeTransport(&Runtime{})
			defer n.Close()
			var mu sync.Mutex
			var states []string
			var evidence, id string
			finished := 0
			refused := errors.New("synthetic notice failure")
			wrapped := n.TaskDriver(shellWorker(tc.script), NativeTaskOptions{Root: root,
				Changed: func(record NativeAgentRecord, h *driver.Handle, _ error) {
					mu.Lock()
					defer mu.Unlock()
					if record.Supervisor.PID == 0 || record.TaskID != "a" {
						t.Errorf("told of %+v", record)
					}
					if h == nil {
						states = append(states, "started")
					} else {
						states = append(states, record.Outcome)
					}
				},
				Retain: func(_, recordID, text string, record NativeAgentRecord) error {
					id, evidence = recordID, text
					if record.AttemptID == "" {
						t.Error("evidence without its attempt")
					}
					return errors.New("synthetic: evidence cannot be written")
				},
				Finished: func(_ context.Context, h *driver.Handle, record NativeAgentRecord, _ marshal.HandIn, _ error, waiting bool) error {
					finished++
					if h == nil || waiting || record.TaskID != "a" {
						t.Errorf("finished with %+v, waiting %v", record, waiting)
					}
					return refused
				},
			})
			req := attemptTestRequest(t)
			req.Repository = root
			h, err := wrapped.Launch(t.Context(), req)
			if err != nil {
				t.Fatal(err)
			}
			if tc.stop {
				eventually(t, "output of a running worker", func() bool {
					text, err := WorkerOutput(root, "run", "a", time.Time{}, 1<<10)
					return err == nil && strings.Contains(text, "synthetic result") && strings.Contains(text, "synthetic note")
				})
				if file := WorkerOutputFile(root, "run", "a", time.Time{}); file == "" {
					t.Error("no file to follow while the worker runs")
				}
				if found, err := n.StopTask(t.Context(), "task-run-a"); !found || err != nil {
					t.Fatal(found, err)
				}
				if got := oneAttempt(t, root).Outcome; got != "stopped by operator" {
					t.Errorf("outcome = %q", got)
				}
				mu.Lock()
				if !slices.Equal(states, []string{"started", "stopped"}) {
					t.Errorf("told %q", states)
				}
				mu.Unlock()
			} else {
				if _, err := wrapped.Wait(t.Context(), h); !errors.Is(err, refused) {
					t.Errorf("the notice failure was lost: %v", err)
				}
				mu.Lock()
				if !slices.Equal(states, []string{"started", tc.state}) || finished != 1 {
					t.Errorf("told %q, finished %d times", states, finished)
				}
				mu.Unlock()
			}
			if id != "task-run-a" || !strings.Contains(evidence, "synthetic result for ") || !strings.Contains(evidence, "Error output:\nsynthetic note") || strings.Contains(evidence, syntheticMail) {
				t.Errorf("evidence of %q = %q", id, evidence)
			}
		})
	}
}

// A task without a worker process, such as an imported result, leaves no
// evidence and is not announced as started.
func TestTaskWithoutAProcessIsNotShown(t *testing.T) {
	root := stateRoot(t)
	n := newHostNativeTransport(&Runtime{})
	defer n.Close()
	wrapped := n.TaskDriver(driver.Governed{Run: func(context.Context, driver.Request) ([]marshal.CommandRecord, error) { return nil, nil }}, NativeTaskOptions{Root: root,
		Preflight: func(context.Context, string, string) error { t.Error("sign-in was checked"); return nil },
		Retain:    func(string, string, string, NativeAgentRecord) error { t.Error("evidence was kept"); return nil },
		Changed: func(_ NativeAgentRecord, h *driver.Handle, _ error) {
			if h == nil {
				t.Error("a worker process was announced")
			}
		},
	})
	req := attemptTestRequest(t)
	req.Task.ImportedResult = &marshal.ImportedResult{TaskID: "TASK-synthetic"}
	h, err := wrapped.Launch(t.Context(), req)
	if err != nil {
		t.Fatal(err)
	}
	for _, view := range n.Tasks() {
		if view.Record.Supervisor.PID != 0 {
			t.Errorf("a process is listed: %+v", view.Record)
		}
	}
	_, _ = wrapped.Wait(t.Context(), h) // there is no result to collect here
}

func TestWorkerOutputIsTheMaskedEndOfTheNewestWorker(t *testing.T) {
	root := stateRoot(t)
	if text, err := WorkerOutput(root, "run", "a", time.Time{}, 100); text != "" || err != nil {
		t.Fatalf("nothing saved gives %q, %v", text, err)
	}
	save := func(started time.Time, text string) {
		group, err := savedOutputGroup(root, "run", "a")
		if err != nil {
			t.Fatal(err)
		}
		log, err := createGovernedOutput(group, started, "codex")
		if err != nil {
			t.Fatal(err)
		}
		_, _ = log.Stdout().Write([]byte(text))
		code := 0
		if err := endGovernedOutput(log, &code); err != nil {
			t.Fatal(err)
		}
	}
	now := time.Now()
	save(now.Add(-time.Hour), "synthetic older worker\n")
	save(now, strings.Repeat("synthetic line\n", 1000)+"write to "+syntheticMail+"\nthe end\n")
	text, err := WorkerOutput(root, "run", "a", now, 200)
	if err != nil || !strings.HasPrefix(text, "[The earlier output is left out here.]\nsynthetic line\n") || !strings.HasSuffix(text, "\nthe end\n") || strings.Contains(text, syntheticMail) || len(text) > 300 {
		t.Errorf("end = %q, %v", text, err)
	}
	if text, err := WorkerOutput(root, "run", "a", now.Add(time.Minute), 200); text != "" || err != nil {
		t.Errorf("an earlier worker's output was used: %q, %v", text, err)
	}
	data, err := os.ReadFile(WorkerOutputFile(root, "run", "a", now))
	if err != nil || !strings.HasSuffix(string(data), "the end\n") {
		t.Errorf("file = %d bytes, %v", len(data), err)
	}
}

// governedShell runs script as the worker process of a governed task, through
// the runner every governed worker uses.
func governedShell(t *testing.T, root string) (r *Runtime, run func(ctx context.Context, script string) (adapter.ProcessResult, error)) {
	t.Helper()
	s, _ := nativeFixture(t)
	r = &Runtime{store: s.Store, layout: project.Layout{Root: root}}
	runner := &taskLaunchRunner{runtime: r, taskID: "TASK-synthetic", base: worker.New(time.Minute, time.Second, 4<<20)}
	return r, func(ctx context.Context, script string) (adapter.ProcessResult, error) {
		ctx, end := r.trackWorker(ctx, "run", "a", "codex")
		defer end()
		return runner.Run(context.WithValue(ctx, providerTurnKey{}, true), adapter.Command{Path: "/bin/sh", Args: []string{"-c", script}, Dir: t.TempDir(), Heartbeat: func() {}, HeartbeatInterval: time.Second})
	}
}

func savedGoverned(t *testing.T, root string) (string, workerlog.Record) {
	t.Helper()
	dirs, err := filepath.Glob(statepath.Path(root, "attempts", "*", "*"))
	if err != nil || len(dirs) == 0 {
		t.Fatalf("saved = %v, %v", dirs, err)
	}
	slices.Sort(dirs)
	record, err := workerlog.Load(dirs[len(dirs)-1])
	if err != nil {
		t.Fatal(err)
	}
	return string(record.Stdout.Head) + "|" + string(record.Stderr.Head), record
}

// The output of a governed worker can be read while it runs, and stays when it
// fails or is stopped. Private text never reaches the disk.
func TestGovernedOutputIsSavedWhileTheWorkerRuns(t *testing.T) {
	root := stateRoot(t)
	r, run := governedShell(t, root)
	gate := filepath.Join(t.TempDir(), "go")
	line := `{"type":"item.completed","item":{"type":"agent_message","text":"synthetic step for ` + syntheticMail + ` with ` + syntheticToken + `"}}`
	const plain = "synthetic plain text"
	started := time.Now()
	done := make(chan error, 1)
	go func() {
		result, err := run(context.WithoutCancel(t.Context()), "echo '"+line+"'; echo '"+plain+"' >&2; while [ ! -e '"+gate+"' ]; do sleep 0.05; done; echo last; exit 3")
		if result.ExitCode != 3 {
			err = errors.Join(err, errors.New("the worker's exit code was changed"))
		} else {
			err = nil
		}
		done <- err
	}()
	eventually(t, "output of the running worker", func() bool {
		text, err := WorkerOutput(root, "run", "a", started, 1<<16)
		return err == nil && strings.Contains(text, "synthetic step") && strings.Contains(text, plain)
	})
	if text, record := savedGoverned(t, root); record.State == workerlog.Finished || strings.Contains(text, syntheticMail) || strings.Contains(text, syntheticToken) {
		t.Errorf("while running: %v %q", record.State, text)
	}
	if err := os.WriteFile(gate, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := <-done; err != nil {
		t.Fatal(err)
	}
	text, record := savedGoverned(t, root)
	if record.State != workerlog.Finished || record.ExitCode == nil || *record.ExitCode != 3 || !strings.Contains(text, "\nlast\n") {
		t.Errorf("failed worker = %+v, %q", record.State, text)
	}

	// The end of the run does not save it a second time.
	code := 3
	req := driver.Request{Repository: root, RunID: "run", Task: marshal.Task{PlanTaskID: "a", Worker: "codex"}, Worktree: t.TempDir()}
	var said []string
	r.saveGovernedOutput(&MarshalService{RecordActivity: func(line string) { said = append(said, line) }}, req, started, governedOutput{stdout: line, exitCode: &code})
	if dirs, _ := filepath.Glob(statepath.Path(root, "attempts", "*", "*")); len(dirs) != 1 || len(said) != 0 {
		t.Errorf("saved %d times, said %q", len(dirs), said)
	}

	// A stopped worker has no result.
	ctx, stop := context.WithCancel(t.Context())
	started = time.Now()
	go func() {
		result, err := run(ctx, "echo '"+line+"'; sleep 60")
		if err == nil && !result.Cancelled {
			err = errors.New("the stop was lost")
		} else {
			err = nil
		}
		done <- err
	}()
	eventually(t, "output of the second worker", func() bool {
		text, err := WorkerOutput(root, "run", "a", started, 1<<16)
		return err == nil && strings.Contains(text, "synthetic step")
	})
	stop()
	if err := <-done; err != nil {
		t.Error(err)
	}
	if _, record := savedGoverned(t, root); record.State != workerlog.Unfinished || record.ExitCode != nil {
		t.Errorf("stopped worker = %+v", record)
	}
	if dirs, _ := filepath.Glob(statepath.Path(root, "attempts", "*", "*")); len(dirs) != 2 {
		t.Errorf("workers saved = %d", len(dirs))
	}
}

// Text is written only when all of what may hold one private value is there.
func TestGovernedTextWaitsForWholeValues(t *testing.T) {
	now := time.Now()
	var m maskedText
	add := func(text string) { m.add([]byte(text)); m.at = now }
	add("plain\n{\"half\":")
	if got := m.take(now, false); got != "" {
		t.Errorf("taken early: %q", got)
	}
	add("1}\nafter\n")
	if got := m.take(now, false); got != "plain\n{\"half\":1}\n" {
		t.Errorf("whole JSON line = %q", got)
	}
	if got := m.take(now, false); got != "" {
		t.Errorf("plain text did not wait: %q", got)
	}
	add("cut")
	if got := m.take(now.Add(maskedTextWait), false); got != "after\n" {
		t.Errorf("after a while = %q", got)
	}
	if got := m.take(now, true); got != "cut" || m.text != nil {
		t.Errorf("at the end = %q", got)
	}

	// A line that is too long is left out, and the next one is kept.
	add("before\n" + strings.Repeat("x", maskedLineMax+1))
	add("rest\nnext\n")
	if got := m.take(now, true); got != "before\n[A line is left out here: it was too long.]\nnext\n" {
		t.Errorf("long line = %.200q", got)
	}
}

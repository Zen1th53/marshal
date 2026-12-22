//go:build linux || darwin

package app

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/Zen1th53/marshal/internal/events"
	"github.com/Zen1th53/marshal/internal/marshal"
	"github.com/Zen1th53/marshal/internal/marshal/driver"
	"github.com/Zen1th53/marshal/internal/processgroup"
	"github.com/Zen1th53/marshal/internal/project"
	"github.com/Zen1th53/marshal/internal/statepath"
	"github.com/Zen1th53/marshal/internal/testutil/tmuxshim"
	"github.com/Zen1th53/marshal/internal/tmux"
	"github.com/Zen1th53/marshal/internal/workerlog"
	"github.com/Zen1th53/marshal/internal/workerterminal"
)

func eventually(t *testing.T, what string, done func() bool) {
	t.Helper()
	for deadline := time.Now().Add(20 * time.Second); !done(); time.Sleep(10 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatalf("%s: waited too long", what)
		}
	}
}

func shellWorker(script string) driver.Native {
	return driver.Native{Provider: "fake", Binary: "/bin/sh", Args: func(driver.Request) []string { return []string{"-c", script} }, Parse: func([]byte) []marshal.CommandRecord { return nil }}
}

func attemptTestRequest(t *testing.T) driver.Request {
	return driver.Request{RunID: "run", Task: marshal.Task{PlanTaskID: "a", Worker: "fake", BaseCommit: "base"}, Worktree: t.TempDir(), Brief: "work"}
}

func oneAttempt(t *testing.T, root string) NativeAgentRecord {
	t.Helper()
	records, err := WorkerAttempts(root)
	if err != nil || len(records) != 1 {
		t.Fatalf("recorded attempts = %+v, %v", records, err)
	}
	return records[0]
}

func nativeFixture(t *testing.T) (*MarshalService, string) {
	t.Helper()
	s, repo := marshalFixture(t, 1)
	draft := s.Model.(marshalFakeModel).draft
	draft.Tasks[0].Mode = marshal.Native
	s.Model = marshalFakeModel{draft: draft, review: marshal.Review{Verdict: marshal.VerdictAccept, Reviewer: "marshal"}}
	return s, repo
}

func approveNative(t *testing.T, s *MarshalService) {
	t.Helper()
	if _, err := s.StartPlanning(t.Context(), "run", "write", marshal.Budget{}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Approve(t.Context(), "run"); err != nil {
		t.Fatal(err)
	}
}

// A real worker runs from dispatch to hand-in without any window, and nothing
// Marshal does for a worker is missing. tmux is never called.
func TestWindowlessWorkerGetsEveryDuty(t *testing.T) {
	shim := tmuxshim.Install(t)
	s, _ := nativeFixture(t)
	root := resolvedTempDir(t)
	runtime := &Runtime{store: s.Store, layout: project.Layout{Root: root}}
	n := newHostNativeTransport(runtime)
	defer n.Close()

	gate := filepath.Join(t.TempDir(), "go")
	inner := shellWorker(`printf '%s' "$SYNTHETIC_SETTING" > a.txt; while [ ! -e '` + gate + `' ]; do sleep 0.05; done`)
	var signIns, configured int
	options := NativeTaskOptions{Root: root, Service: s, Windowless: true,
		Preflight: func(_ context.Context, provider, binary string) error {
			if provider != "worker" || binary != "/bin/sh" {
				t.Errorf("sign-in check of %q %q", provider, binary)
			}
			signIns++
			return nil
		},
		Configure: func(d driver.Driver, identity func() NativeAgentRecord) driver.Driver {
			configured++
			native := d.(driver.Native)
			native.ConfigureLaunch = func(_ context.Context, _ driver.Request, args, env []string) ([]string, []string, func(), error) {
				if identity().TaskID != "a" {
					t.Errorf("driver settings for %+v", identity())
				}
				return args, append(env, "SYNTHETIC_SETTING=on"), func() {}, nil
			}
			return native
		},
	}
	s.Drivers["worker"] = n.TaskDriver(inner, options)
	approveNative(t, s)
	if err := NativeAgentCompletion(root, "task-run-a")(9); err != nil { // an earlier launch
		t.Fatal(err)
	}
	d, err := s.Dispatch(t.Context(), "run", "a", "write")
	if err != nil {
		t.Fatal(err)
	}
	if signIns != 1 || configured != 1 {
		t.Errorf("sign-in checks %d, driver settings %d", signIns, configured)
	}
	outcome := NativeAgentOutcomePath(root, "task-run-a")
	if _, err := os.Stat(outcome); !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("the earlier outcome is still there: %v", err)
	}
	record := oneAttempt(t, root)
	if record.RunID != "run" || record.TaskID != "a" || record.Provider != "worker" || record.Pane != "" || record.Outcome != "working" || record.StartedAt.IsZero() {
		t.Errorf("record = %+v", record)
	}
	if alive, err := processgroup.RunningReference(record.Supervisor); err != nil || !alive {
		t.Errorf("recorded process %+v: %v %v", record.Supervisor, alive, err)
	}
	if views := n.Tasks(); len(views) != 1 || views[0].Record.AttemptID != record.AttemptID {
		t.Errorf("listed workers = %+v", views)
	}
	if beats := runtime.WorkerBeats("run"); len(beats) != 1 || beats[0].TaskID != "a" {
		t.Errorf("registered attempts = %+v", beats)
	}
	if live := runtime.WorkerLiveness("run"); len(live) != 1 || live[0].Process != ProcessLive || live[0].AttemptID != record.AttemptID {
		t.Errorf("liveness = %+v", live)
	}
	if exited, _ := runtime.verifyMarshalWorkerExit(t.Context(), "run", "a"); exited {
		t.Error("a running worker counts as exited")
	}

	if err := os.WriteFile(gate, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	handin, err := s.CollectHandIn(t.Context(), "run", d)
	if err != nil || handin.ResultCommit == "" {
		t.Fatalf("hand-in %+v: %v", handin, err)
	}
	if got := marshalGit(t, d.Handle.Worktree(), "show", handin.ResultCommit+":a.txt"); got != "on" {
		t.Errorf("driver settings reached the worker as %q", got)
	}
	if code, err := os.ReadFile(outcome); err != nil || string(code) != "0" {
		t.Errorf("outcome = %q, %v", code, err)
	}
	if ended := oneAttempt(t, root); ended.Outcome != "completed" || ended.AttemptID != record.AttemptID || ended.Supervisor != record.Supervisor {
		t.Errorf("ended record = %+v", ended)
	}
	if exited, _ := runtime.verifyMarshalWorkerExit(t.Context(), "run", "a"); !exited || len(n.Tasks()) != 0 {
		t.Error("the ended worker is still listed")
	}
	shim.AssertNoCalls()
}

// How a worker ended is watched and recorded without a window.
func TestWindowlessWorkerEnd(t *testing.T) {
	shim := tmuxshim.Install(t)
	for name, tc := range map[string]struct {
		script string
		end    func(*testing.T, *NativeTransport, driver.Driver, *driver.Handle, context.CancelFunc)
		want   string
	}{
		"failed":       {script: "exit 3", want: "failed"},
		"signed out":   {script: "echo 'synthetic: not logged in' >&2; exit 1", want: "unavailable"},
		"only a quote": {script: "echo 'synthetic: not logged in' >&2", want: "exited"},
		"stopped": {script: "sleep 60", want: "stopped by operator", end: func(t *testing.T, n *NativeTransport, _ driver.Driver, _ *driver.Handle, _ context.CancelFunc) {
			if found, err := n.StopTask(t.Context(), "task-run-a"); !found || err != nil {
				t.Fatal(found, err)
			}
		}},
		"order ended": {script: "sleep 60", want: "stopped", end: func(_ *testing.T, _ *NativeTransport, _ driver.Driver, h *driver.Handle, cancel context.CancelFunc) {
			cancel()
			<-h.Done()
		}},
		"host closed": {script: "sleep 60", want: "stopped", end: func(t *testing.T, n *NativeTransport, _ driver.Driver, _ *driver.Handle, _ context.CancelFunc) {
			if err := n.Close(); err != nil {
				t.Fatal(err)
			}
		}},
	} {
		t.Run(name, func(t *testing.T) {
			root := t.TempDir()
			n := newHostNativeTransport(&Runtime{})
			defer n.Close()
			wrapped := n.TaskDriver(shellWorker(tc.script), NativeTaskOptions{Root: root, Windowless: true,
				AuthFailure: func(_, text string) bool { return strings.Contains(text, "not logged in") }})
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			h, err := wrapped.Launch(ctx, attemptTestRequest(t))
			if err != nil {
				t.Fatal(err)
			}
			if tc.end != nil {
				tc.end(t, n, wrapped, h, cancel)
			}
			eventually(t, tc.want, func() bool { return oneAttempt(t, root).Outcome == tc.want })
			eventually(t, "attempt ended", func() bool { return len(n.runtime.WorkerBeats("run")) == 0 })
			path, _ := WorkerAttemptPath(root, oneAttempt(t, root).AttemptID)
			if data, _ := os.ReadFile(path); bytes.Contains(data, []byte("not logged in")) {
				t.Error("worker output was stored in the record")
			}
			info, err := os.Stat(path)
			if err != nil || info.Mode().Perm() != 0o600 {
				t.Errorf("record mode: %v %v", info, err)
			}
		})
	}
	shim.AssertNoCalls()
}

// The final record keeps a failure that Wait reports as an ended task.
func TestWindowlessWaitKeepsTheFailure(t *testing.T) {
	root := t.TempDir()
	n := NewNativeTransport()
	defer n.Close()
	wrapped := n.TaskDriver(shellWorker("exit 3"), NativeTaskOptions{Root: root, Windowless: true})
	h, err := wrapped.Launch(t.Context(), attemptTestRequest(t))
	if err != nil {
		t.Fatal(err)
	}
	_, _ = wrapped.Wait(t.Context(), h)
	if got := oneAttempt(t, root).Outcome; got != "failed" || len(n.Tasks()) != 0 {
		t.Fatalf("outcome %q, tasks %d", got, len(n.Tasks()))
	}
}

// A failed sign-in check or a launch that starts no process leaves nothing.
func TestRefusedLaunchLeavesNoAttempt(t *testing.T) {
	root := t.TempDir()
	runtime := &Runtime{}
	n := newHostNativeTransport(runtime)
	defer n.Close()
	signedOut := errors.New("synthetic: signed out")
	for name, tc := range map[string]struct {
		inner     driver.Native
		preflight error
	}{
		"signed out":        {shellWorker("exit 0"), signedOut},
		"incomplete driver": {func() driver.Native { d := shellWorker("exit 0"); d.Args = nil; return d }(), nil},
	} {
		wrapped := n.TaskDriver(tc.inner, NativeTaskOptions{Root: root, Windowless: true, Preflight: func(context.Context, string, string) error { return tc.preflight }})
		if _, err := wrapped.Launch(t.Context(), attemptTestRequest(t)); err == nil || tc.preflight != nil && !errors.Is(err, tc.preflight) {
			t.Fatalf("%s: launch = %v", name, err)
		}
		if records, err := WorkerAttempts(root); err != nil || len(records) != 0 || len(n.Tasks()) != 0 || len(runtime.WorkerLiveness("run")) != 0 {
			t.Fatalf("%s: left %+v, %v", name, records, err)
		}
	}
}

// Every attempt is registered once. A governed run registers its own, under
// the identity of the saved record.
func TestGovernedAttemptIsRegisteredOnce(t *testing.T) {
	shim := tmuxshim.Install(t)
	root := t.TempDir()
	runtime := &Runtime{}
	n := newHostNativeTransport(runtime)
	defer n.Close()
	entered, leave := make(chan struct{}), make(chan struct{})
	governed := driver.Governed{Provider: "fake", Run: func(ctx context.Context, req driver.Request) ([]marshal.CommandRecord, error) {
		ctx, untrack := runtime.trackWorker(ctx, req.RunID, req.Task.PlanTaskID, req.Task.Worker)
		defer untrack()
		noteWorkerBeat(ctx)
		if err := workerterminal.ReportIdentity(ctx, workerterminal.Identity{ExecutionRunID: "synthetic-execution", CanonicalTaskID: "synthetic-task"}); err != nil {
			return nil, err
		}
		close(entered)
		<-leave
		return nil, nil
	}}
	wrapped := n.TaskDriver(governed, NativeTaskOptions{Root: root, Windowless: true})
	h, err := wrapped.Launch(t.Context(), attemptTestRequest(t))
	if err != nil {
		t.Fatal(err)
	}
	<-entered
	record := oneAttempt(t, root)
	if record.ExecutionRunID != "synthetic-execution" || record.CanonicalTaskID != "synthetic-task" {
		t.Errorf("identity = %+v", record)
	}
	if live := runtime.WorkerLiveness("run"); len(live) != 1 || live[0].AttemptID != record.AttemptID {
		t.Errorf("registered attempts = %+v, want one with %s", live, record.AttemptID)
	}
	close(leave)
	<-h.Done()
	if err := wrapped.Cancel(h); err != nil {
		t.Fatal(err)
	}
	if code, err := os.ReadFile(NativeAgentOutcomePath(root, "task-run-a")); err != nil || string(code) != "0" {
		t.Errorf("outcome = %q, %v", code, err)
	}
	shim.AssertNoCalls()
}

// A worker without a window keeps its launch receipt and worker slot. One with
// a window is launched directly, as before.
func TestWindowlessLaunchIsHeld(t *testing.T) {
	shim := tmuxshim.Install(t)
	f := newLaunchFixture(t)
	n := NewNativeTransport()
	defer n.Close()
	root := t.TempDir()
	if driver.HoldsLaunch(n.TaskDriver(f.worker, NativeTaskOptions{Root: root})) {
		t.Error("a launch into a window is held")
	}
	if driver.HoldsLaunch(n.TaskDriver(shellWorkerWithoutHold{}, NativeTaskOptions{Root: root, Windowless: true})) {
		t.Error("a driver without a startup barrier claims one")
	}
	f.s.Drivers["worker"] = n.TaskDriver(f.worker, NativeTaskOptions{Root: root, Windowless: true})

	// Refused before the worker was released: nothing ran, nothing is left.
	f.journal.crashAt = driver.LaunchReceipted
	if _, err := f.s.Dispatch(t.Context(), "run", "a", "write"); err == nil {
		t.Fatal("launch without a receipt succeeded")
	}
	if records, err := WorkerAttempts(root); err != nil || len(records) != 0 || len(n.Tasks()) != 0 {
		t.Fatalf("refused launch left %+v, %v", records, err)
	}
	f.expectRelaunchOnce(t, f.crashedKey(t))
	if got := oneAttempt(t, root).Outcome; got != "completed" {
		t.Errorf("outcome = %q", got)
	}
	shim.AssertNoCalls()
}

type shellWorkerWithoutHold struct{ driver.Driver }

// The default is still a window, and a window that cannot open still refuses
// the launch.
func TestWorkersOpenAWindowByDefault(t *testing.T) {
	shim := tmuxshim.Install(t)
	root := t.TempDir()
	n := NewNativeTransport()
	defer n.Close()
	wrapped := n.TaskDriver(shellWorker("exit 0"), NativeTaskOptions{Root: root, Session: tmux.SessionName(root),
		Relay: func(context.Context, string, string, string, bool) ([]string, error) {
			return []string{"/bin/true"}, nil
		}})
	if _, err := wrapped.Launch(t.Context(), attemptTestRequest(t)); err == nil {
		t.Fatal("launched without its window")
	}
	if len(shim.Calls()) == 0 {
		t.Error("no window was requested")
	}
}

func stateFiles(t *testing.T, root string) map[string]string {
	t.Helper()
	files := map[string]string{}
	err := filepath.WalkDir(statepath.Path(root), func(path string, entry fs.DirEntry, err error) error {
		if err != nil || entry.IsDir() {
			return err
		}
		data, err := os.ReadFile(path)
		files[path] = string(data)
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	return files
}

// A project that already has saved values keeps every byte of them, and the
// worker records of version 1.0.x are still recognised.
func TestExistingWorkerRecordsAreKept(t *testing.T) {
	root := resolvedTempDir(t)
	// The fields 1.0.x wrote, for a task and for the chat.
	synthetic := func(pane, role string) string {
		return fmt.Sprintf(`{"state_namespace":%q,"launch_origin":"automated","execution_run_id":"","canonical_task_id":"","run_id":"synthetic_run","project":%q,"session":%q,"id":"task-synthetic_run-old","role":%q,"task_id":"old","provider":"codex","label":"Task old (codex)","window":"synthetic_window","pane":%q,"pane_pid":4242,"supervisor":{"pid":4243,"start":"1"},"outcome":"completed"}`,
			statepath.DirName, tmux.ProjectHash(root), tmux.SessionName(root), role, pane)
	}
	for path, data := range map[string]string{
		NativeAgentRecordPath(root, "%7"):                  synthetic("%7", "task"),
		NativeAgentRecordPath(root, "%8"):                  synthetic("%8", "marshal-chat"),
		NativeAgentOutcomePath(root, "task-synthetic_old"): "0",
		statepath.Path(root, "synthetic_settings.json"):    `{"work_mode":"manual"}`,
	} {
		if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(data), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	before := stateFiles(t, root)
	if old, err := LoadNativeAgentRecord(root, "%7"); err != nil || old.TaskID != "old" || old.PanePID != 4242 {
		t.Fatalf("pane record = %+v, %v", old, err)
	}
	if old := oneAttempt(t, root); old.TaskID != "old" || old.Pane != "%7" || old.AttemptID != "" {
		t.Fatalf("listed = %+v", old)
	}

	n := NewNativeTransport()
	defer n.Close()
	wrapped := n.TaskDriver(shellWorker("exit 0"), NativeTaskOptions{Root: root, Windowless: true})
	h, err := wrapped.Launch(t.Context(), attemptTestRequest(t))
	if err != nil {
		t.Fatal(err)
	}
	_, _ = wrapped.Wait(t.Context(), h)
	records, err := WorkerAttempts(root)
	if err != nil || len(records) != 2 || records[0].TaskID != "old" || records[1].TaskID != "a" {
		t.Fatalf("both kinds = %+v, %v", records, err)
	}
	after := stateFiles(t, root)
	for path, data := range before {
		if after[path] != data {
			t.Errorf("%s changed", filepath.Base(path))
		}
	}

	// A record with a window is written in both places and listed once.
	windowed := records[1]
	windowed.Pane, windowed.Session = "%9", tmux.SessionName(root)
	if err := errors.Join(SaveNativeAgentRecord(root, tmux.SessionName(root), windowed), SaveWorkerAttempt(root, windowed)); err != nil {
		t.Fatal(err)
	}
	if records, err := WorkerAttempts(root); err != nil || len(records) != 2 {
		t.Errorf("listed twice: %+v, %v", records, err)
	}
}

// Only a whole record of this project folder is used.
func TestWorkerAttemptIdentity(t *testing.T) {
	root, other := resolvedTempDir(t), resolvedTempDir(t)
	record := NativeAgentRecord{AttemptID: workerAttemptPrefix + "1", TaskID: "a", Supervisor: processgroup.Reference{PID: os.Getpid(), Start: "1"}}
	if err := SaveWorkerAttempt(root, record); err != nil {
		t.Fatal(err)
	}
	if got, err := LoadWorkerAttempt(root, record.AttemptID); err != nil || got.Supervisor != record.Supervisor || got.Pane != "" {
		t.Fatalf("record without a pane = %+v, %v", got, err)
	}
	if err := os.CopyFS(statepath.Path(other), os.DirFS(statepath.Path(root))); err != nil {
		t.Fatal(err)
	}
	if got, err := LoadWorkerAttempt(other, record.AttemptID); err == nil {
		t.Errorf("a copied project uses %+v", got)
	}
	damaged, _ := WorkerAttemptPath(root, workerAttemptPrefix+"2")
	if err := os.WriteFile(damaged, []byte(`{"attempt_id":`), 0o600); err != nil {
		t.Fatal(err)
	}
	if records, err := WorkerAttempts(root); err == nil || len(records) != 1 {
		t.Errorf("a damaged record: %+v, %v", records, err)
	}
	for _, id := range []string{"", workerAttemptPrefix, "1", workerAttemptPrefix + "../1", workerAttemptPrefix + "a/b"} {
		if err := SaveWorkerAttempt(root, NativeAgentRecord{AttemptID: id}); err == nil {
			t.Errorf("identity %q accepted", id)
		}
	}
}

// savedReplyWorker prints one finished turn, as `codex exec --json` does.
func savedReplyWorker(reply string) driver.Native {
	line, _ := json.Marshal(map[string]any{"type": "item.completed", "item": map[string]any{"id": "item_0", "type": "agent_message", "text": reply}})
	native := driver.Codex("/bin/sh")
	native.Args = func(driver.Request) []string {
		return []string{"-c", "printf done > a.txt; printf '%s\\n' \"$0\" '{\"type\":\"turn.completed\"}'", string(line)}
	}
	return native
}

// Marshal stopped after the worker had ended and before it recorded the
// result, at each point where that can happen. The next start tells the owner
// what the worker left, once. Opening the project decides nothing about the
// task; only a hand-in that was being collected is no longer given up when its
// worker's result is on disk.
func TestRecoveryNamesTheSavedResult(t *testing.T) {
	saved := func(s *MarshalService) (driver.RecoveredAttempt, bool) {
		run, _, err := s.load(t.Context(), "run")
		if err != nil {
			return driver.RecoveredAttempt{}, false
		}
		last, ok, err := driver.LastAttempt(driver.Request{Repository: s.Repository, RunID: "run", Task: run.Tasks[0], Worktree: filepath.Join(s.Worktrees, taskArtifactID("run", run.Tasks[0]))})
		return last, ok && err == nil && last.State == workerlog.Finished
	}
	setup := func(t *testing.T) *MarshalService {
		s, repo := nativeFixture(t)
		if err := os.MkdirAll(statepath.Path(repo), 0o700); err != nil {
			t.Fatal(err)
		}
		s.Drivers["worker"] = savedReplyWorker("synthetic reply")
		approveNative(t, s)
		return s
	}
	dispatch := func(t *testing.T, s *MarshalService) {
		d, err := s.Dispatch(t.Context(), "run", "a", "write")
		if err != nil {
			t.Fatal(err)
		}
		<-d.Handle.Done()
	}
	handIn := func(t *testing.T, s *MarshalService) {
		run, rev, err := s.load(t.Context(), "run")
		if err != nil {
			t.Fatal(err)
		}
		if _, err := s.beginOperation(t.Context(), "run", run, rev, &marshal.LifecycleOperation{Kind: "hand-in", TaskID: "a", Dir: filepath.Join(s.Worktrees, taskArtifactID("run", run.Tasks[0])), Event: events.Event{Type: events.EventTypeMarshalTaskHandedIn}}); err != nil {
			t.Fatal(err)
		}
	}
	for name, crash := range map[string]func(*testing.T, *MarshalService){
		"while launching": func(t *testing.T, s *MarshalService) {
			s.AfterLifecycleEffect = func(kind, _ string) error {
				if kind == "launch" {
					eventually(t, "saved result", func() bool { _, ok := saved(s); return ok })
				}
				return context.Canceled
			}
			if _, err := s.Dispatch(t.Context(), "run", "a", "write"); err == nil {
				t.Fatal("dispatch survived the crash")
			}
			s.AfterLifecycleEffect = nil
		},
		"while working": dispatch,
		"while collecting": func(t *testing.T, s *MarshalService) {
			dispatch(t, s)
			handIn(t, s)
		},
	} {
		t.Run(name, func(t *testing.T) {
			// The same crash with the saved output gone is what recovery did
			// before results were saved.
			var after []marshal.Run
			for _, kept := range []bool{true, false} {
				s := setup(t)
				crash(t, s)
				if !kept {
					if err := os.RemoveAll(statepath.Path(s.Repository, "attempts")); err != nil {
						t.Fatal(err)
					}
				}
				for range 2 { // a second start repeats nothing
					if err := s.RecoverPendingOperations(t.Context()); err != nil {
						t.Fatal(err)
					}
				}
				notices := taskNotices(t, s)
				if !kept {
					if len(notices) != 0 {
						t.Errorf("announced without a saved result: %+v", notices)
					}
				} else if len(notices) != 1 || notices[0].Transition != TaskNoticeWorkerExited || !strings.Contains(notices[0].Summary, "exit code 0") || !strings.Contains(notices[0].Summary, "not checked by Marshal: synthetic reply") {
					t.Errorf("notices = %+v", notices)
				}
				run, _, err := s.load(t.Context(), "run")
				if err != nil {
					t.Fatal(err)
				}
				after = append(after, run)
			}
			if name == "while collecting" {
				if a, b := after[0], after[1]; a.Pause != nil || a.Tasks[0].State != marshal.Dispatched || b.Pause == nil || b.Tasks[0].State != marshal.Escalated {
					t.Errorf("interrupted hand-in: with a saved result %s/%s, without one %s/%s", a.State, a.Tasks[0].State, b.State, b.Tasks[0].State)
				}
				return
			}
			if a, b := after[0], after[1]; a.State != b.State || a.Tasks[0].State != b.Tasks[0].State || (a.Pause == nil) != (b.Pause == nil) || (a.Operation == nil) != (b.Operation == nil) || !maps.Equal(a.Tasks[0].ReturnsByAgent, b.Tasks[0].ReturnsByAgent) {
				t.Errorf("the saved result changed recovery: %s/%s and %s/%s", a.State, a.Tasks[0].State, b.State, b.Tasks[0].State)
			}
		})
	}

	t.Run("an earlier launch", func(t *testing.T) {
		s := setup(t)
		dispatch(t, s)
		dirs, err := filepath.Glob(statepath.Path(s.Repository, "attempts", "*", "*"))
		if err != nil || len(dirs) != 1 {
			t.Fatal(dirs, err)
		}
		if err := os.Rename(dirs[0], filepath.Join(filepath.Dir(dirs[0]), "000001-1-codex")); err != nil {
			t.Fatal(err)
		}
		if last, ok := saved(s); !ok || last.Started.UnixMilli() != 1 {
			t.Fatalf("saved = %+v", last)
		}
		if err := s.RecoverPendingOperations(t.Context()); err != nil {
			t.Fatal(err)
		}
		if n := taskNotices(t, s); len(n) != 0 {
			t.Errorf("announced an earlier launch: %+v", n)
		}
	})

	t.Run("a worker of this process", func(t *testing.T) {
		s := setup(t)
		d, err := s.Dispatch(t.Context(), "run", "a", "write")
		if err != nil {
			t.Fatal(err)
		}
		<-d.Handle.Done()
		s.markDispatchLive("run", []MarshalDispatch{d})
		defer s.clearDispatchLive("run", "a")
		if err := s.RecoverPendingOperations(t.Context()); err != nil {
			t.Fatal(err)
		}
		if n := taskNotices(t, s); len(n) != 0 {
			t.Errorf("announced a worker that is still collected: %+v", n)
		}
	})
}

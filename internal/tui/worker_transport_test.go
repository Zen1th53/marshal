//go:build linux

package tui

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/Zen1th53/marshal/internal/adapter"
	"github.com/Zen1th53/marshal/internal/app"
	"github.com/Zen1th53/marshal/internal/marshal"
	"github.com/Zen1th53/marshal/internal/marshal/driver"
	"github.com/Zen1th53/marshal/internal/processgroup"
	"github.com/Zen1th53/marshal/internal/statepath"
	"github.com/Zen1th53/marshal/internal/testutil/processcheck"
	"github.com/Zen1th53/marshal/internal/testutil/testgit"
	"github.com/Zen1th53/marshal/internal/testutil/tmuxshim"
	"github.com/Zen1th53/marshal/internal/tmux"
	"github.com/Zen1th53/marshal/internal/worker"
)

// workerWorkspace is a project folder with its workspace. Any call to tmux
// fails the test.
func workerWorkspace(t *testing.T) *Workspace {
	t.Helper()
	shim := tmuxshim.Install(t)
	repo := testgit.New(t)
	if err := os.WriteFile(filepath.Join(repo.Path(), ".git", "info", "exclude"), []byte(statepath.DirName+"/\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(statepath.Path(repo.Path()), 0o700); err != nil {
		t.Fatal(err)
	}
	w := NewWorkspace(nil, "project", "session")
	w.workDir = repo.Path()
	t.Cleanup(func() {
		w.Close()
		shim.AssertNoCalls()
	})
	return w
}

// workerDriver wraps inner the way every worker of a run is wrapped.
func workerDriver(w *Workspace, inner driver.Driver) driver.Driver {
	service := &app.MarshalService{Drivers: map[string]driver.Driver{"test": inner}}
	w.wrapServiceDriversForTmux(service)
	return service.Drivers["test"]
}

func shellWorker(script string) driver.Native {
	return driver.Native{Provider: "test", Binary: "/bin/sh", Args: func(req driver.Request) []string {
		return []string{"-c", script, "fixture", req.RunID}
	}, Parse: func([]byte) []marshal.CommandRecord { return nil }}
}

func workerRequest(t *testing.T, w *Workspace, run, task string) driver.Request {
	t.Helper()
	worktree := filepath.Join(t.TempDir(), "worktree")
	gitOutputInDir(t, w.workDir, "worktree", "add", "-q", "--detach", worktree)
	return driver.Request{Repository: w.workDir, RunID: run, Worktree: worktree, Brief: "task instruction",
		Task: marshal.Task{PlanTaskID: task, Worker: "test", BaseCommit: gitOutputInDir(t, w.workDir, "rev-parse", "HEAD")}}
}

func shownWorker(w *Workspace, id string) *activeTmuxAgent {
	w.tmuxMu.Lock()
	defer w.tmuxMu.Unlock()
	if a := w.tmuxActiveWins[id]; a != nil {
		return copyAgentLocked(a)
	}
	return nil
}

func waitForWorker(t *testing.T, what string, done func() bool) {
	t.Helper()
	for deadline := time.Now().Add(ptyWait(10 * time.Second)); !done(); time.Sleep(10 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatalf("%s: waited too long", what)
		}
	}
}

func workerInboxText(w *Workspace) string {
	data, _ := os.ReadFile(inboxPath(w.workDir, "marshal"))
	return string(data)
}

func keptEvidence(w *Workspace, id string) string {
	data, _ := os.ReadFile(statepath.Path(w.workDir, "evidence", id+"-latest.txt"))
	return string(data)
}

// A worker is listed on the Board, followed, and its result, notices and
// evidence arrive, all without a window.
func TestWorkerNeedsNoWindow(t *testing.T) {
	w := workerWorkspace(t)
	gate := filepath.Join(t.TempDir(), "go")
	d := workerDriver(w, shellWorker("echo synthetic output; echo 'Reconnecting... 2/5'; while [ ! -e '"+gate+"' ]; do sleep .02; done; echo synthetic end"))
	req := workerRequest(t, w, "RUN-one", "task-a")
	h, err := d.Launch(t.Context(), req)
	if err != nil {
		t.Fatal(err)
	}
	const id = "task-RUN-one-task-a"
	a := shownWorker(w, id)
	if a == nil || a.paneID != "" || a.role != "task" || a.taskID != "task-a" || a.runID != "RUN-one" || a.state != "working" || !a.readOnly || !workerRuns(agentRecord{Supervisor: a.supervisor}) {
		t.Fatalf("shown worker = %+v", a)
	}
	waitForWorker(t, "the Board's worker", func() bool {
		workers := w.boardWorkers("RUN-one")
		return len(workers) == 1 && workers[0].Provider == "test" && workers[0].TaskID == "task-a" && workers[0].Pane == "" && workers[0].Wait == "test is reconnecting (2/5)"
	})
	if len(w.boardWorkers("RUN-other")) != 0 {
		t.Error("the worker is listed under another run")
	}
	if _, err := d.Launch(t.Context(), req); err == nil {
		t.Error("the same task got a second worker")
	}
	if err := os.WriteFile(gate, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	handin, err := d.Wait(t.Context(), h)
	if err != nil {
		t.Fatal(err)
	}
	if len(handin.RuntimeObserved) == 0 || !strings.Contains(handin.RuntimeObserved[0].Output, "synthetic end") {
		t.Errorf("observed = %+v", handin.RuntimeObserved)
	}
	if text := keptEvidence(w, id); !strings.Contains(text, "synthetic output") || !strings.Contains(text, "synthetic end") {
		t.Errorf("evidence = %q", text)
	}
	if text := workerInboxText(w); !strings.Contains(text, "Task task-a attempt 1") || !strings.Contains(text, "waits for review") || strings.Contains(text, "failed") {
		t.Errorf("inbox = %q", text)
	}
	if shownWorker(w, id) != nil || len(w.boardWorkers("RUN-one")) != 0 {
		t.Error("the ended worker is still listed")
	}
	if code, err := os.ReadFile(agentOutcomePath(w.workDir, id)); err != nil || string(code) != "0" {
		t.Errorf("outcome = %q, %v", code, err)
	}
}

func TestFailedWorkerIsAnnounced(t *testing.T) {
	w := workerWorkspace(t)
	d := workerDriver(w, shellWorker("echo synthetic failure; exit 7"))
	h, err := d.Launch(t.Context(), workerRequest(t, w, "RUN", "a"))
	if err != nil {
		t.Fatal(err)
	}
	_, _ = d.Wait(t.Context(), h)
	w.tmuxMu.Lock()
	alert := w.tmuxAlerts["RUN:a"]
	w.tmuxMu.Unlock()
	if text := workerInboxText(w); !strings.HasSuffix(alert, ": failed") || !strings.Contains(text, "Task a attempt 1") || !strings.Contains(text, "failed") || strings.Contains(text, "waits for review") {
		t.Errorf("alert %q, inbox %q", alert, text)
	}
	if text := keptEvidence(w, "task-RUN-a"); !strings.Contains(text, "synthetic failure") {
		t.Errorf("evidence = %q", text)
	}
}

// Every attempt's exit is announced under its own attempt, also when Marshal
// restarts in between, and no exit says that the task is complete.
func TestEachAttemptIsAnnouncedOnceAcrossARestart(t *testing.T) {
	w := workerWorkspace(t)
	for _, returned := range []int{0, 1} {
		next := NewWorkspace(nil, "project", "session")
		next.workDir = w.workDir
		d := workerDriver(next, shellWorker("exit 0"))
		req := workerRequest(t, next, "RUN", "a")
		req.Task.ReturnsByAgent = map[string]int{"test": returned}
		h, err := d.Launch(t.Context(), req)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := d.Wait(t.Context(), h); err != nil {
			t.Fatal(err)
		}
		next.Close()
	}
	text := workerInboxText(w)
	for _, attempt := range []string{"Task a attempt 1", "Task a attempt 2"} {
		if !strings.Contains(text, attempt) {
			t.Errorf("%s is missing:\n%s", attempt, text)
		}
	}
	if strings.Contains(text, "completed") || strings.Contains(text, "attempt 3") {
		t.Errorf("an exit announced completion:\n%s", text)
	}
}

// /stop ends every worker by its process, keeps what it printed, and the same
// task can be started again.
func TestStopEndsWorkersByTheirProcess(t *testing.T) {
	t.Run("all workers", func(t *testing.T) {
		stopEndsWorkers(t, func(w *Workspace) error {
			if text := w.StopAllWorkers(t.Context()); !strings.Contains(text, "Stopped all") {
				return errors.New(text)
			}
			return nil
		})
	})
	t.Run("the run", func(t *testing.T) {
		stopEndsWorkers(t, func(w *Workspace) error {
			return w.stopWorkers(t.Context(), w.liveWorkers())
		})
	})
}

func stopEndsWorkers(t *testing.T, stop func(*Workspace) error) {
	w := workerWorkspace(t)
	d := workerDriver(w, shellWorker("echo synthetic output of $1; sleep 60"))
	handles := map[string]*driver.Handle{}
	refs := map[string]processgroup.Reference{}
	for _, run := range []string{"first", "second"} { // the same task name in two runs
		h, err := d.Launch(t.Context(), workerRequest(t, w, run, "same"))
		if err != nil {
			t.Fatal(err)
		}
		id := "task-" + run + "-same"
		handles[run], refs[run] = h, shownWorker(w, id).supervisor
		waitForWorker(t, "the worker's output", func() bool {
			text, err := app.WorkerOutput(w.workDir, run, "same", time.Time{}, 1<<10)
			return err == nil && strings.Contains(text, "output of "+run)
		})
	}
	if refs["first"] == refs["second"] {
		t.Fatal("two workers share one process")
	}
	if err := stop(w); err != nil {
		t.Fatal(err)
	}
	for run, h := range handles {
		_, _ = d.Wait(t.Context(), h)
		if workerMayRun(agentRecord{Supervisor: refs[run]}) {
			t.Errorf("the worker of %s still runs", run)
		}
		if text := keptEvidence(w, "task-"+run+"-same"); !strings.Contains(text, "output of "+run) {
			t.Errorf("evidence of %s = %q", run, text)
		}
	}
	if text := workerInboxText(w); strings.Contains(text, "failed") {
		t.Errorf("a stop is told as a failure:\n%s", text)
	}
	w.syncHostTasks()
	if len(w.boardWorkers("first"))+len(w.boardWorkers("second")) != 0 {
		t.Error("a stopped worker is still listed")
	}
	h, err := d.Launch(t.Context(), workerRequest(t, w, "first", "same"))
	if err != nil {
		t.Fatalf("the task cannot be started again: %v", err)
	}
	if a := shownWorker(w, "task-first-same"); a == nil || a.supervisor == refs["first"] {
		t.Errorf("shown worker = %+v", a)
	}
	if err := d.Cancel(h); err != nil {
		t.Fatal(err)
	}
}

// supervisedSleep is a worker process that an earlier Marshal left behind.
func supervisedSleep(t *testing.T) processgroup.Reference {
	t.Helper()
	cmd := exec.Command("sleep", "120")
	if err := processgroup.Wrap(cmd); err != nil {
		t.Fatal(err)
	}
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	done := make(chan struct{})
	go func() { _ = cmd.Wait(); close(done) }()
	t.Cleanup(func() { _ = cmd.Process.Kill(); <-done })
	ref, err := processgroup.Identify(cmd)
	if err != nil {
		t.Fatal(err)
	}
	return ref
}

// After a crash the workers that still run are found by the identity of their
// process and can be stopped. A chat in an old window is neither taken over
// nor closed, and a process that only has the same number is not a worker.
func TestSurvivingWorkersAreFoundByIdentity(t *testing.T) {
	w := workerWorkspace(t)
	survivor, chat, windowed := supervisedSleep(t), supervisedSleep(t), supervisedSleep(t)
	reused := chat
	reused.Start = "1"
	gone := processgroup.Reference{PID: 1 << 30, Start: "1"}
	for id, ref := range map[string]processgroup.Reference{"survivor": survivor, "reused": reused, "gone": gone} {
		if err := app.SaveWorkerAttempt(w.workDir, agentRecord{AttemptID: "ATTEMPT-" + id, ID: "task-RUN-" + id, RunID: "RUN", TaskID: id, Role: "task", Provider: "test", Label: "Task " + id, Supervisor: ref, Outcome: "working", StartedAt: time.Now().UTC()}); err != nil {
			t.Fatal(err)
		}
	}
	// What version 1.0.x wrote for a chat and a worker in a window.
	session := tmux.SessionName(w.workDir)
	for _, record := range []agentRecord{
		{ID: "marshal-chat", Role: "marshal-chat", Provider: "codex", Pane: "%7", PanePID: chat.PID, Supervisor: chat, Outcome: "working"},
		{ID: "task-RUN-windowed", Role: "task", RunID: "RUN", TaskID: "windowed", Provider: "test", Label: "Task windowed", Pane: "%8", PanePID: windowed.PID, Supervisor: windowed, Outcome: "working"},
		{ID: "codex", Role: "worker", Provider: "codex", Pane: "%9", PanePID: chat.PID, Supervisor: chat, Outcome: "working"},
	} {
		record.Session, record.Project = session, tmux.ProjectHash(w.workDir)
		if err := app.SaveNativeAgentRecord(w.workDir, session, record); err != nil {
			t.Fatal(err)
		}
	}
	chatRecord, err := os.ReadFile(agentRecordPath(w.workDir, "%7"))
	if err != nil {
		t.Fatal(err)
	}

	for range 2 { // looking twice finds nothing new
		w.recoverSurvivingWorkers(w.workDir)
	}
	w.tmuxMu.Lock()
	var shown []string
	for id := range w.tmuxActiveWins {
		shown = append(shown, id)
	}
	w.tmuxMu.Unlock()
	slices.Sort(shown)
	if !slices.Equal(shown, []string{"ATTEMPT-survivor", "task-RUN-windowed"}) {
		t.Fatalf("found %q", shown)
	}
	var tasks []string
	for _, x := range w.boardWorkers("RUN") {
		tasks = append(tasks, x.TaskID)
	}
	if !slices.Equal(tasks, []string{"survivor", "windowed"}) {
		t.Errorf("the Board lists %q", tasks)
	}

	// Its task can get a new worker while the old one still runs.
	d := workerDriver(w, shellWorker("sleep 60"))
	h, err := d.Launch(t.Context(), workerRequest(t, w, "RUN", "survivor"))
	if err != nil {
		t.Fatal(err)
	}
	if shownWorker(w, "task-RUN-survivor") == nil || shownWorker(w, "ATTEMPT-survivor") == nil {
		t.Error("one of the two workers is not shown")
	}
	if text := w.StopAllWorkers(t.Context()); !strings.Contains(text, "Stopped all") {
		t.Fatal(text)
	}
	_, _ = d.Wait(t.Context(), h)
	for name, ref := range map[string]processgroup.Reference{"survivor": survivor, "windowed": windowed} {
		if workerMayRun(agentRecord{Supervisor: ref}) {
			t.Errorf("%s still runs", name)
		}
	}
	waitForWorker(t, "the list without them", func() bool { return len(w.boardWorkers("RUN")) == 0 })
	if !workerMayRun(agentRecord{Supervisor: chat}) {
		t.Error("the old chat was stopped")
	}
	if after, err := os.ReadFile(agentRecordPath(w.workDir, "%7")); err != nil || string(after) != string(chatRecord) {
		t.Errorf("the old chat's record changed: %s, %v", after, err)
	}
}

// The workers belong to the host: another terminal sees the same process and
// starts no second one.
func TestWorkerIsTheSameInAnotherTerminal(t *testing.T) {
	shim := tmuxshim.Install(t)
	_, runtime := realControlWorkspace(t, "transport-session")
	host, err := app.NewExecutionHost(runtime)
	if err != nil {
		t.Fatal(err)
	}
	defer host.Shutdown(context.Background())
	open := func(session string) *Workspace {
		w := NewWorkspace(runtime.Store(), runtime.ProjectID(), session)
		w.workDir = runtime.ProjectRoot()
		w.AttachRuntime(runtime, runtime.AdmittedProjectIdentity())
		w.AttachExecutionHost(host)
		return w
	}
	first := open("first")
	req := workerRequest(t, first, "RUN", "a")
	// Opened in a folder below the project: everything still goes to the project.
	first.workDir = filepath.Join(first.workDir, "below")
	if err := os.Mkdir(first.workDir, 0o700); err != nil {
		t.Fatal(err)
	}
	gate, launches := filepath.Join(t.TempDir(), "release"), filepath.Join(t.TempDir(), "launches")
	inner := shellWorker("echo started >> '" + launches + "'; while [ ! -e '" + gate + "' ]; do sleep .02; done; echo synthetic end")
	service := &app.MarshalService{Drivers: map[string]driver.Driver{"test": inner}, GovernedDrivers: map[string]driver.Driver{"test": inner}}
	first.wrapServiceDriversForTmux(service)
	for _, drivers := range []map[string]driver.Driver{service.Drivers, service.GovernedDrivers} {
		if _, ok := drivers["test"].(*app.NativeTaskDriver); !ok {
			t.Fatal("a worker has no transport")
		}
	}
	d := service.Drivers["test"]
	h, err := d.Launch(t.Context(), req)
	if err != nil {
		t.Fatal(err)
	}
	defer d.Cancel(h)
	before := shownWorker(first, "task-RUN-a")
	if before == nil {
		t.Fatal("the worker is not shown")
	}
	first.Close()
	second := open("second")
	defer second.Close()
	second.observeHostTasks()
	second.recoverSurvivingWorkers(second.workDir)
	if a := shownWorker(second, "task-RUN-a"); a == nil || a.supervisor != before.supervisor || len(second.boardWorkers("RUN")) != 1 {
		t.Fatalf("the second terminal shows %+v", a)
	}
	if _, err := d.Launch(t.Context(), req); err == nil {
		t.Fatal("the same task got a second worker")
	}
	if err := os.WriteFile(gate, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := d.Wait(t.Context(), h); err != nil {
		t.Fatal(err)
	}
	if raw, err := os.ReadFile(launches); err != nil || string(raw) != "started\n" {
		t.Errorf("launches = %q, %v", raw, err)
	}
	if text := keptEvidence(second, "task-RUN-a"); !strings.Contains(text, "synthetic end") {
		t.Errorf("evidence = %q", text)
	}
	shim.AssertNoCalls()
}

// An imported result is checked without a worker: none is shown and nothing
// is kept as a worker's evidence.
func TestImportedResultShowsNoWorker(t *testing.T) {
	w := workerWorkspace(t)
	entered, leave := make(chan struct{}), make(chan struct{})
	d := workerDriver(w, driver.Governed{Run: func(context.Context, driver.Request) ([]marshal.CommandRecord, error) {
		close(entered)
		<-leave
		return nil, nil
	}})
	req := workerRequest(t, w, "RUN", "imported")
	req.Task.ImportedResult = &marshal.ImportedResult{TaskID: "TASK-synthetic", BaseCommit: req.Task.BaseCommit, ResultCommit: req.Task.BaseCommit}
	h, err := d.Launch(t.Context(), req)
	if err != nil {
		t.Fatal(err)
	}
	<-entered
	w.syncHostTasks()
	if len(w.boardWorkers("RUN")) != 0 {
		t.Error("a worker is shown")
	}
	close(leave)
	if _, err := d.Wait(t.Context(), h); err != nil {
		t.Fatal(err)
	}
	if text := keptEvidence(w, "task-RUN-imported"); text != "" {
		t.Errorf("evidence = %q", text)
	}
}

// Nothing a worker started outlives it.
func TestWorkerLeavesNoProcessBehind(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	for _, mode := range []string{"native", "governed"} {
		t.Run(mode, func(t *testing.T) {
			w := workerWorkspace(t)
			processcheck.CompletionWithin(t, 5*time.Second, func(script string) error {
				var inner driver.Driver = shellWorker(script)
				if mode == "governed" {
					inner = driver.Governed{Run: func(ctx context.Context, req driver.Request) ([]marshal.CommandRecord, error) {
						result, err := worker.New(time.Second, 50*time.Millisecond, 4096).Run(ctx, adapter.Command{Path: "/bin/sh", Args: []string{"-c", script}, Dir: req.Worktree})
						if err == nil && result.ExitCode != 0 {
							err = fmt.Errorf("exit %d", result.ExitCode)
						}
						return nil, err
					}}
				}
				d := workerDriver(w, inner)
				h, err := d.Launch(t.Context(), workerRequest(t, w, "RUN", "completion"))
				if err != nil {
					return err
				}
				_, err = d.Wait(t.Context(), h)
				return err
			})
		})
	}
}

// A closed workspace starts no worker, and closing it stops those it owns.
func TestClosingTheWorkspaceStopsItsWorkers(t *testing.T) {
	w := workerWorkspace(t)
	d := workerDriver(w, shellWorker("sleep 60"))
	h, err := d.Launch(t.Context(), workerRequest(t, w, "RUN", "a"))
	if err != nil {
		t.Fatal(err)
	}
	ref := shownWorker(w, "task-RUN-a").supervisor
	w.Close()
	<-h.Done()
	if workerMayRun(agentRecord{Supervisor: ref}) {
		t.Error("the worker outlived its workspace")
	}
	if _, err := d.Launch(t.Context(), workerRequest(t, w, "RUN", "b")); !errors.Is(err, os.ErrClosed) {
		t.Errorf("launch after the end = %v", err)
	}
}

// Outside tmux a worker keeps its identity, notices and place in the list: the
// service Marshal builds there has the same wrapped drivers.
func TestServiceOutsideTmuxWrapsWorkerDrivers(t *testing.T) {
	shim := tmuxshim.Install(t)
	t.Setenv("TMUX", "")
	t.Setenv("MARSHAL_TEST_FORCE_TMUX", "")
	_, w := settingsWorkspace(t)
	service, err := w.marshalServiceForProvider("claude")
	if err != nil {
		t.Fatal(err)
	}
	if len(service.Drivers) == 0 || len(service.GovernedDrivers) == 0 {
		t.Fatal("the service has no drivers; the test proves nothing")
	}
	for _, drivers := range []map[string]driver.Driver{service.Drivers, service.GovernedDrivers} {
		for name, d := range drivers {
			if _, ok := d.(*app.NativeTaskDriver); !ok {
				t.Errorf("driver %s is not wrapped: %T", name, d)
			}
		}
	}
	shim.AssertNoCalls()
}

//go:build linux || darwin

package app

import (
	"context"
	"encoding/json"
	"errors"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/Zen1th53/marshal/internal/authz"
	"github.com/Zen1th53/marshal/internal/marshal"
	"github.com/Zen1th53/marshal/internal/marshal/driver"
	"github.com/Zen1th53/marshal/internal/processgroup"
	"github.com/Zen1th53/marshal/internal/statepath"
	"github.com/Zen1th53/marshal/internal/workerlog"
)

// saveTestWorker writes what one ended worker leaves behind.
func saveTestWorker(t *testing.T, root, runID, taskID string, change func(*NativeAgentRecord)) string {
	t.Helper()
	id, err := newWorkerAttemptID()
	if err != nil {
		t.Fatal(err)
	}
	record := NativeAgentRecord{AttemptID: id, RunID: runID, TaskID: taskID, Role: "task", Outcome: "completed", StartedAt: time.Now().UTC()}
	if change != nil {
		change(&record)
	}
	if err := SaveWorkerAttempt(root, record); err != nil {
		t.Fatal(err)
	}
	return id
}

func saveTestOutput(t *testing.T, root, runID, taskID, text string) string {
	t.Helper()
	dir := statepath.Path(root, workerOutputDir, workerOutputName(runID, taskID), "000001-1700000000000-claude")
	log, err := workerlog.Create(dir, workerlog.DefaultLimits())
	if err != nil {
		t.Fatal(err)
	}
	if _, err := log.Stdout().Write([]byte(text + "\n")); err != nil {
		t.Fatal(err)
	}
	if err := log.Finish(0); err != nil {
		t.Fatal(err)
	}
	return dir
}

func putTestRun(t *testing.T, r *Runtime, id string, state marshal.RunState, tasks ...string) {
	t.Helper()
	run := marshal.Run{PlanID: "plan", PlanVersion: 1, Settings: marshal.DefaultSettings(), State: state}
	for _, task := range tasks {
		run.Tasks = append(run.Tasks, marshal.Task{PlanTaskID: task})
	}
	if _, err := r.store.SetMarshalRun(t.Context(), r.ProjectID(), id, run, 0); err != nil {
		t.Fatal(err)
	}
}

func listOldRecords(t *testing.T, r *Runtime) map[string]OldWorkerRecords {
	t.Helper()
	list, err := r.OldWorkerRecords(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	byRun := map[string]OldWorkerRecords{}
	for _, e := range list {
		byRun[e.RunID] = e
	}
	return byRun
}

func isGone(path string) bool {
	_, err := os.Lstat(path)
	return errors.Is(err, fs.ErrNotExist)
}

func cleanupRuntime(t *testing.T) (*Runtime, context.Context) {
	t.Helper()
	r := runtimeForPlan(t)
	local, err := r.OpenLocalControl(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	return r, local.Context(t.Context())
}

// The owner sees the closed runs and removes exactly the chosen one.
func TestOwnerRemovesOldWorkerRecords(t *testing.T) {
	r, owner := cleanupRuntime(t)
	root := r.layout.Root
	putTestRun(t, r, "old", marshal.Closed, "a")
	putTestRun(t, r, "other", marshal.Closed, "a")
	id := saveTestWorker(t, root, "old", "a", nil)
	output := saveTestOutput(t, root, "old", "a", strings.Repeat("x", 5000))
	otherID := saveTestWorker(t, root, "other", "a", nil)
	otherOutput := saveTestOutput(t, root, "other", "a", "kept")
	foreign := statepath.Path(root, workerOutputDir, "notes.txt")
	if err := os.WriteFile(foreign, []byte("mine"), 0o600); err != nil {
		t.Fatal(err)
	}

	// The folder name is the one the worker driver reads.
	saved, ok, err := driver.LastAttempt(driver.Request{Repository: root, RunID: "old", Task: marshal.Task{PlanTaskID: "a"}, Worktree: t.TempDir()})
	if err != nil || !ok || saved.State != workerlog.Finished {
		t.Fatalf("the driver does not find this output: %+v %v %v", saved, ok, err)
	}

	list := listOldRecords(t, r)
	entry := list["old"]
	if len(list) != 2 || entry.Workers != 1 || entry.Bytes < 5000 || entry.Last.IsZero() {
		t.Fatalf("list = %+v", list)
	}
	freed, err := r.RemoveOldWorkerRecords(owner, []string{entry.Revision, entry.Revision})
	if err != nil || freed != entry.Bytes {
		t.Fatalf("freed %d of %d: %v", freed, entry.Bytes, err)
	}
	record, _ := WorkerAttemptPath(root, id)
	if !isGone(record) || !isGone(filepath.Dir(output)) {
		t.Error("the chosen records are still there")
	}
	otherRecord, _ := WorkerAttemptPath(root, otherID)
	if isGone(otherRecord) || isGone(otherOutput) || isGone(foreign) {
		t.Error("something that was not chosen is gone")
	}
	if runs, err := r.store.MarshalRuns(t.Context(), r.ProjectID()); err != nil || len(runs) != 2 {
		t.Errorf("the runs changed: %d %v", len(runs), err)
	}
}

// A checkout that was cut off and moved aside is offered with its run. A
// task's own folder never is.
func TestOwnerRemovesCutOffCheckouts(t *testing.T) {
	r, owner := cleanupRuntime(t)
	putTestRun(t, r, "old", marshal.Closed, "a")
	putTestRun(t, r, "open", marshal.Dispatching, "a")
	folder := func(name string) string {
		path := filepath.Join(r.layout.Worktrees, name)
		if err := os.MkdirAll(path, 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(path, "a.txt"), []byte("half"), 0o600); err != nil {
			t.Fatal(err)
		}
		return path
	}
	aside := folder(worktreeTaskID("old", "a") + ".interrupted-1")
	kept := []string{folder(worktreeTaskID("old", "a")), folder(worktreeTaskID("open", "a") + ".interrupted-1")}
	list := listOldRecords(t, r)
	if len(list) != 1 || list["old"].Bytes != 4 || list["old"].Workers != 1 {
		t.Fatalf("list = %+v", list)
	}
	if _, err := r.RemoveOldWorkerRecords(owner, []string{list["old"].Revision}); err != nil || !isGone(aside) {
		t.Fatalf("the cut-off checkout is still there: %v", err)
	}
	for _, path := range kept {
		if isGone(path) {
			t.Errorf("%s is gone", path)
		}
	}
}

func TestRecordsThatMayBeNeededAreNotOffered(t *testing.T) {
	live, ok, err := processgroup.ReferenceOf(os.Getpid())
	if err != nil || !ok {
		t.Fatal(ok, err)
	}
	gone := processgroup.Reference{PID: live.PID, Start: live.Start + "0"}
	for name, c := range map[string]struct {
		state   marshal.RunState
		change  func(*NativeAgentRecord)
		offered bool
	}{
		"closed":                    {marshal.Closed, nil, true},
		"open":                      {marshal.Dispatching, nil, false},
		"waiting for the owner":     {marshal.AwaitingUser, nil, false},
		"worker runs":               {marshal.Closed, func(r *NativeAgentRecord) { r.Supervisor = live }, false},
		"worker cannot be proved":   {marshal.Closed, func(r *NativeAgentRecord) { r.Outcome = "working" }, false},
		"worker ended with Marshal": {marshal.Closed, func(r *NativeAgentRecord) { r.Outcome, r.Supervisor = "working", gone }, true},
	} {
		t.Run(name, func(t *testing.T) {
			r, _ := cleanupRuntime(t)
			putTestRun(t, r, "run", c.state, "a")
			saveTestWorker(t, r.layout.Root, "run", "a", c.change)
			saveTestOutput(t, r.layout.Root, "run", "a", "text")
			if _, offered := listOldRecords(t, r)["run"]; offered != c.offered {
				t.Fatalf("offered = %v, want %v", offered, c.offered)
			}
		})
	}
}

// Records of no known task could belong to work that goes on, so they are
// offered only while no run is open and every record can be read.
func TestRecordsOfNoKnownRun(t *testing.T) {
	r, _ := cleanupRuntime(t)
	root := r.layout.Root
	saveTestOutput(t, root, "forgotten", "a", "text")
	if e, ok := listOldRecords(t, r)[""]; !ok || e.Workers != 1 {
		t.Fatalf("not offered: %+v", e)
	}
	path, err := WorkerAttemptPath(root, workerAttemptPrefix+"damaged")
	if err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte("{"), 0o600); err != nil {
		t.Fatal(err)
	}
	if list := listOldRecords(t, r); len(list) != 0 {
		t.Fatalf("offered beside a damaged record: %+v", list)
	}
	// Written before this computer was started, so what it names is gone.
	old := time.Now().AddDate(-1, 0, 0)
	if err := os.Chtimes(path, old, old); err != nil {
		t.Fatal(err)
	}
	if e := listOldRecords(t, r)[""]; len(e.paths) != 2 {
		t.Fatalf("an old damaged record is not offered: %+v", e)
	}
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	putTestRun(t, r, "now", marshal.Dispatching, "b")
	if list := listOldRecords(t, r); len(list) != 0 {
		t.Fatalf("offered while a run is open: %+v", list)
	}
}

func TestRemovalNeedsTheOwnerAndAnUnchangedList(t *testing.T) {
	r, owner := cleanupRuntime(t)
	root := r.layout.Root
	putTestRun(t, r, "run", marshal.Closed, "a", "b")
	output := saveTestOutput(t, root, "run", "a", "text")
	shown := listOldRecords(t, r)["run"].Revision
	if _, err := r.RemoveOldWorkerRecords(t.Context(), []string{shown}); !errors.Is(err, authz.ErrDenied) {
		t.Errorf("without the owner: %v", err)
	}
	added := saveTestOutput(t, root, "run", "b", "text")
	if freed, err := r.RemoveOldWorkerRecords(owner, []string{shown}); !errors.Is(err, ErrWorkerRecordsChanged) || freed != 0 {
		t.Errorf("an entry nobody saw: %d %v", freed, err)
	}
	lock := r.ownerLock
	r.ownerLock = nil
	_, err := r.RemoveOldWorkerRecords(owner, []string{listOldRecords(t, r)["run"].Revision})
	r.ownerLock = lock
	if !errors.Is(err, ErrRuntimeOwned) {
		t.Errorf("from a second window: %v", err)
	}
	if isGone(output) || isGone(added) {
		t.Error("a refused removal removed something")
	}
}

// A linked folder leads out of the project. Nothing behind it is listed.
func TestLinkedWorkerRecordsAreRefused(t *testing.T) {
	r, _ := cleanupRuntime(t)
	outside := t.TempDir()
	if err := os.Symlink(outside, statepath.Path(r.layout.Root, workerOutputDir)); err != nil {
		t.Fatal(err)
	}
	if list, err := r.OldWorkerRecords(t.Context()); err == nil {
		t.Fatalf("a linked folder was read: %+v", list)
	}
}

// Attempt records name processes of the old folder. A copy also leaves the
// saved output to the original; after a move it is the only one and stays.
func TestAdoptedProjectTakesNoOldAttempts(t *testing.T) {
	for _, copied := range []bool{true, false} {
		name := map[bool]string{true: "copy", false: "move"}[copied]
		t.Run(name, func(t *testing.T) {
			original := runtimeRepo(t).Path()
			if _, err := Bootstrap(t.Context(), original); err != nil {
				t.Fatal(err)
			}
			saveTestWorker(t, original, "run", "a", nil)
			output := saveTestOutput(t, original, "run", "a", "text")
			journal := []string{"host-journal.db", "host-journal.db-wal", "host-journal.db-shm", "host-journal.db-journal", "host-journal.db.lock"}
			for _, file := range journal {
				if err := os.WriteFile(statepath.Path(original, file), []byte("original"), 0o600); err != nil {
					t.Fatal(err)
				}
			}
			target := filepath.Join(filepath.Dir(original), name+"-"+filepath.Base(original))
			var err error
			if copied {
				err = exec.Command("cp", "-R", original, target).Run()
			} else {
				err = os.Rename(original, target)
			}
			if err != nil {
				t.Fatal(err)
			}
			if err := AdoptProject(t.Context(), target); err != nil {
				t.Fatal(err)
			}
			if records, err := WorkerAttempts(target); err != nil || len(records) != 0 {
				t.Errorf("the project has old attempts: %+v %v", records, err)
			}
			rel, err := filepath.Rel(original, output)
			if err != nil {
				t.Fatal(err)
			}
			if isGone(filepath.Join(target, rel)) != copied {
				t.Errorf("saved output removed = %v, want %v", !copied, copied)
			}
			// A copy must not open the original's conversations and waiting
			// messages. After a move this is the only journal.
			for _, file := range journal {
				if isGone(statepath.Path(target, file)) != copied {
					t.Errorf("%s removed = %v, want %v", file, !copied, copied)
				}
				if data, err := os.ReadFile(statepath.Path(original, file)); copied && (err != nil || string(data) != "original") {
					t.Errorf("the original's %s changed: %q %v", file, data, err)
				}
			}
			if copied {
				if records, err := WorkerAttempts(original); err != nil || len(records) != 1 || isGone(output) {
					t.Errorf("the original changed: %+v %v", records, err)
				}
			}
		})
	}
}

// What the journal keeps of a command has no password in it.
func TestSessionDecisionMasksCommandPasswords(t *testing.T) {
	for _, command := range []string{
		"curl -X POST https://example.test -u sample:two-wordsZ",
		"curl -sSu 'sample:two wordsZ' https://example.test",
		`DB_PASSWORD="two wordsZ" ./run`,
		"APP_DB_PASSWORD='two wordsZ' ./run",
	} {
		input, err := json.Marshal(map[string]string{"command": command})
		if err != nil {
			t.Fatal(err)
		}
		if got := describeToolInput(input); got == "" || strings.Contains(got, "two") || strings.Contains(got, "wordsZ") {
			t.Errorf("%q is described as %q", command, got)
		}
	}
}

//go:build linux || darwin

package app

import (
	"bytes"
	"context"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/Zen1th53/marshal/internal/artifact"
	"github.com/Zen1th53/marshal/internal/events"
	"github.com/Zen1th53/marshal/internal/execution"
	"github.com/Zen1th53/marshal/internal/marshal"
	"github.com/Zen1th53/marshal/internal/marshal/driver"
	"github.com/Zen1th53/marshal/internal/model"
	"github.com/Zen1th53/marshal/internal/statepath"
	"github.com/Zen1th53/marshal/internal/workerlog"
)

// An ended worker is listed with its own run, task and hand-in attempt until
// its task gets another attempt, and never as the worker of that attempt.
func TestEndedWorkerStaysWithItsHandIn(t *testing.T) {
	r, clock := clockedRuntime()
	task := marshal.Task{PlanTaskID: "T-1", Worker: "claude", State: marshal.Dispatched}
	list := func(change func(*marshal.Task)) []WorkerResult {
		next := task
		change(&next)
		return r.WorkerResults("R", marshal.Run{State: marshal.Dispatching, Tasks: []marshal.Task{next}})
	}
	same := func(*marshal.Task) {}

	_, end := r.trackWorker(t.Context(), "R", "T-1", "claude")
	if got := list(same); len(got) != 0 {
		t.Fatalf("a running worker is listed as ended: %+v", got)
	}
	clock.Add(time.Minute)
	end()
	clock.Add(endedAttemptTTL + time.Hour)
	got := list(same)
	if len(got) != 1 || got[0].RunID != "R" || got[0].TaskID != "T-1" || got[0].Attempt != 1 || got[0].AttemptID == "" || got[0].Provider != "claude" ||
		got[0].Ended.Sub(got[0].Started) != time.Minute || got[0].ResultCommit != "" || got[0].Read {
		t.Fatalf("ended worker = %+v", got)
	}
	if live := r.RunLiveness("R", marshal.Run{Tasks: []marshal.Task{task}}); len(live) != 1 || live[0].Process != ProcessExited || live[0].AttemptID != got[0].AttemptID {
		t.Errorf("finished worker reads as %+v", live)
	}

	r.bindWorkerResult("R", "T-1", 1, marshal.HandIn{Worker: "claude", Model: "synthetic-model", ResultCommit: "commit-1"})
	handedIn := func(t *marshal.Task) { t.State, t.ResultCommit = marshal.HandedIn, "commit-1" }
	if got := list(handedIn); len(got) != 1 || got[0].ResultCommit != "commit-1" || got[0].Model != "synthetic-model" || got[0].Read {
		t.Errorf("handed in = %+v", got)
	}
	accepted := func(t *marshal.Task) { handedIn(t); t.State = marshal.Accepted }
	if got := list(accepted); len(got) != 1 || !got[0].Read {
		t.Errorf("accepted = %+v", got)
	}
	acceptedTask := task
	accepted(&acceptedTask)
	if live := r.RunLiveness("R", marshal.Run{Tasks: []marshal.Task{acceptedTask}}); len(live) != 0 {
		t.Errorf("a worker whose hand-in was read is still shown: %+v", live)
	}
	for name, change := range map[string]func(*marshal.Task){
		"returned":       func(t *marshal.Task) { t.State = marshal.Returned },
		"next attempt":   func(t *marshal.Task) { t.ReturnsByAgent = map[string]int{"claude": 1} },
		"later hand-in":  func(t *marshal.Task) { handedIn(t); t.EvidenceAttemptBase = 1 },
		"another result": func(t *marshal.Task) { handedIn(t); t.ResultCommit = "commit-2" },
		"another worker": func(t *marshal.Task) { handedIn(t); t.Worker = "codex" },
		"cancelled":      func(t *marshal.Task) { t.State = marshal.Cancelled },
	} {
		if got := list(change); len(got) != 0 {
			t.Errorf("%s shows the earlier worker: %+v", name, got)
		}
	}
	if got := r.WorkerResults("other", marshal.Run{Tasks: []marshal.Task{task}}); len(got) != 0 {
		t.Errorf("another run shows it: %+v", got)
	}
	if got := r.WorkerResults("R", marshal.Run{State: marshal.Closed, Tasks: []marshal.Task{acceptedTask}}); len(got) != 0 {
		t.Errorf("a closed run shows it: %+v", got)
	}

	// The next worker of the task takes its place at launch, also when the
	// earlier process is only now seen to end.
	_, endEarlier := r.trackWorker(t.Context(), "R", "T-1", "claude")
	_, endLater := r.trackWorker(t.Context(), "R", "T-1", "claude")
	endEarlier()
	if got := list(same); len(got) != 0 {
		t.Errorf("an earlier worker is listed beside a running one: %+v", got)
	}
	endLater()
	if got := list(same); len(got) != 1 {
		t.Errorf("last worker = %+v", got)
	}
	r.forgetWorkerResult("R", "T-1")
	if got := list(same); len(got) != 0 {
		t.Errorf("a new launch shows the earlier worker: %+v", got)
	}

	for i := range workerResultsKept + 5 {
		_, end := r.trackWorker(t.Context(), "R", "T-many-"+string(rune('a'+i%26))+strings.Repeat("x", i/26), "claude")
		end()
	}
	if n := len(r.workerBeats.results); n != workerResultsKept {
		t.Errorf("%d ended workers are remembered", n)
	}
}

// countedWorker is a worker whose launches are counted, and that ends with
// the given exit code.
func countedWorker(t *testing.T, script string) (driver.Native, func() int) {
	t.Helper()
	launches := filepath.Join(t.TempDir(), "launches")
	native := savedReplyWorker("synthetic reply")
	args := native.Args
	native.Args = func(req driver.Request) []string {
		argv := slices.Clone(args(req))
		argv[1] = "printf x >> '" + launches + "'; " + argv[1] + "; " + script
		return argv
	}
	return native, func() int {
		data, _ := os.ReadFile(launches)
		return len(data)
	}
}

// Marshal stopped after a worker had finished and before its hand-in was
// recorded. When the run goes on, the work is handed in with its checks and the
// worker's words, and the worker is not started again. Without a result that
// proves this, the task is built again as before.
func TestSavedResultIsHandedInAfterACrash(t *testing.T) {
	type crash func(*testing.T, *MarshalService)
	dispatch := func(t *testing.T, s *MarshalService) {
		d, err := s.Dispatch(t.Context(), "run", "a", "write")
		if err != nil {
			t.Fatal(err)
		}
		<-d.Handle.Done()
	}
	collecting := func(t *testing.T, s *MarshalService) {
		dispatch(t, s)
		run, rev, err := s.load(t.Context(), "run")
		if err != nil {
			t.Fatal(err)
		}
		if _, err := s.beginOperation(t.Context(), "run", run, rev, &marshal.LifecycleOperation{Kind: "hand-in", TaskID: "a", Dir: filepath.Join(s.Worktrees, taskArtifactID("run", run.Tasks[0])), Event: events.Event{Type: events.EventTypeMarshalTaskHandedIn}}); err != nil {
			t.Fatal(err)
		}
	}
	launching := func(t *testing.T, s *MarshalService) {
		s.AfterLifecycleEffect = func(kind, _ string) error {
			if kind == "launch" {
				eventually(t, "saved result", func() bool {
					found, _ := filepath.Glob(statepath.Path(s.Repository, "attempts", "*", "*", "result*"))
					return len(found) == 1
				})
			}
			return context.Canceled
		}
		if _, err := s.Dispatch(t.Context(), "run", "a", "write"); err == nil {
			t.Fatal("dispatch survived the crash")
		}
		s.AfterLifecycleEffect = nil
	}
	attempt := func(t *testing.T, s *MarshalService) string {
		dirs, err := filepath.Glob(statepath.Path(s.Repository, "attempts", "*", "*"))
		if err != nil || len(dirs) != 1 {
			t.Fatal(dirs, err)
		}
		return dirs[0]
	}
	for _, test := range []struct {
		name, script string
		crash        crash
		used         bool
	}{
		{"while launching", ":", launching, true},
		{"between exit and hand-in", ":", dispatch, true},
		{"while collecting", ":", collecting, true},
		{"failed worker", "exit 3", dispatch, false},
		{"result not stored", ":", func(t *testing.T, s *MarshalService) {
			dispatch(t, s)
			found, _ := filepath.Glob(filepath.Join(attempt(t, s), "result*"))
			if len(found) == 0 {
				t.Fatal("no stored result to remove")
			}
			for _, path := range found {
				if err := os.Remove(path); err != nil {
					t.Fatal(err)
				}
			}
		}, false},
		{"record older than the launch", ":", func(t *testing.T, s *MarshalService) {
			dispatch(t, s)
			dir := attempt(t, s)
			if err := os.Rename(dir, filepath.Join(filepath.Dir(dir), "000001-1-codex")); err != nil {
				t.Fatal(err)
			}
		}, false},
	} {
		t.Run(test.name, func(t *testing.T) {
			s, repo := nativeFixture(t)
			if err := os.MkdirAll(statepath.Path(repo), 0o700); err != nil {
				t.Fatal(err)
			}
			native, launches := countedWorker(t, test.script)
			s.Drivers["worker"] = native
			approveNative(t, s)
			test.crash(t, s)
			if err := s.RecoverPendingOperations(t.Context()); err != nil {
				t.Fatal(err)
			}
			opened, err := s.Snapshot(t.Context(), "run")
			if err != nil || opened.Tasks[0].State != marshal.Dispatched || opened.Tasks[0].ResultCommit != "" {
				t.Fatalf("opening the project changed the task: %+v, %v", opened.Tasks[0], err)
			}
			run, err := s.Resume(t.Context(), "run")
			if err != nil {
				t.Fatal(err)
			}
			if n := launches(); n != 1 {
				t.Errorf("the worker was started %d times", n)
			}
			task := run.Tasks[0]
			if !test.used {
				if task.State == marshal.HandedIn || task.State == marshal.Accepted || task.State == marshal.Merged {
					t.Fatalf("an unproved result was handed in: %+v", task)
				}
				return
			}
			if task.State != marshal.HandedIn || task.ResultCommit == "" || run.Pause != nil || run.Operation != nil {
				t.Fatalf("task %s %s, pause %+v, operation %+v", task.State, task.ResultCommit, run.Pause, run.Operation)
			}
			stored, err := s.Store.GetMarshalHandIn(t.Context(), "run", "a", MarshalReviewAttempt(task))
			if err != nil {
				t.Fatal(err)
			}
			h := stored.Value
			if h.ResultCommit != task.ResultCommit || !strings.Contains(h.Diff, "+done") || !slices.Equal(h.Claims, []string{"synthetic reply"}) {
				t.Errorf("hand-in = %+v", h)
			}
			if len(h.CheckResults) != 1 || !h.CheckResults[0].Passed || len(h.RuntimeObserved) != 2 || h.RuntimeObserved[1].Command != h.CheckResults[0].Command {
				t.Errorf("Marshal's own check: %+v, observed %+v", h.CheckResults, h.RuntimeObserved)
			}
			if again, err := s.Resume(t.Context(), "run"); err != nil || again.Tasks[0].ResultCommit != task.ResultCommit || launches() != 1 {
				t.Errorf("second resume: %+v, %v, %d launches", again.Tasks[0], err, launches())
			}
		})
	}
}

// The output of a governed worker is kept like that of a native one: private,
// masked in what is on disk, cut to the limits, and one record for each run.
func TestGovernedOutputIsSaved(t *testing.T) {
	repo := t.TempDir()
	req := driver.Request{Repository: repo, RunID: "run", Task: marshal.Task{PlanTaskID: "a", Worker: "codex"}, Worktree: t.TempDir()}
	turn := func(text string) string {
		return `{"type":"item.completed","item":{"id":"item_0","type":"agent_message","text":"` + text + `"}}` + "\n" + `{"type":"turn.completed"}` + "\n"
	}
	code := 0
	if err := writeGovernedOutput(req, time.Now(), governedOutput{stdout: turn("no state folder")}); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(statepath.Path(repo)); err == nil {
		t.Fatal("a state folder was created")
	}
	if err := os.Mkdir(statepath.Path(repo), 0o700); err != nil {
		t.Fatal(err)
	}

	const mail = "synthetic.person@example.com"
	token := "ghp_" + strings.Repeat("a1B2", 9)
	started := time.Now()
	r, s := &Runtime{}, &MarshalService{}
	r.saveGovernedOutput(s, req, started, governedOutput{stdout: turn("done for " + mail + " with " + token), stderr: "note " + mail + "\n", exitCode: &code})
	last, ok, err := driver.LastAttempt(req)
	if err != nil || !ok || last.State != workerlog.Finished || last.ExitCode == nil || *last.ExitCode != 0 || !last.Ended || last.Provider != "codex" || last.Started.UnixMilli() != started.UnixMilli() {
		t.Fatalf("saved output = %+v, %v, %v", last, ok, err)
	}
	if !strings.HasPrefix(last.Reply, "done for ") {
		t.Errorf("reply = %q", last.Reply)
	}
	err = filepath.WalkDir(statepath.Path(repo, "attempts"), func(path string, entry fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		info, err := entry.Info()
		if err != nil {
			return err
		}
		if info.Mode().Perm()&0o077 != 0 {
			t.Errorf("%s is readable by others: %v", entry.Name(), info.Mode())
		}
		if entry.IsDir() {
			return nil
		}
		data, err := os.ReadFile(path)
		if bytes.Contains(data, []byte(mail)) || bytes.Contains(data, []byte(token)) {
			t.Errorf("%s holds private text", entry.Name())
		}
		return err
	})
	if err != nil {
		t.Fatal(err)
	}

	// A later run gets its own record. A failure without a known exit code is
	// never a finished one.
	long := strings.Repeat("synthetic line\n", 10_000)
	r.saveGovernedOutput(s, req, started.Add(time.Second), governedOutput{stdout: "stopped\n", stderr: long})
	if last, ok, err = driver.LastAttempt(req); err != nil || !ok || last.State != workerlog.Unfinished || last.ExitCode != nil {
		t.Errorf("second record = %+v, %v, %v", last, ok, err)
	}
	dirs, err := filepath.Glob(statepath.Path(repo, "attempts", "*", "*"))
	if err != nil || len(dirs) != 2 {
		t.Fatalf("records = %v, %v", dirs, err)
	}
	slices.Sort(dirs)
	record, err := workerlog.Load(dirs[1])
	limits := workerlog.DefaultLimits()
	if err != nil || string(record.Stdout.Head) != "stopped\n" || len(record.Stderr.Head) == 0 || int64(len(record.Stderr.Head)) > limits.Stderr {
		t.Errorf("kept %q and %d bytes, %v", record.Stdout.Head, len(record.Stderr.Head), err)
	}

	// Nothing was printed: no record is made.
	r.saveGovernedOutput(s, req, started, governedOutput{exitCode: &code})
	if dirs, _ := filepath.Glob(statepath.Path(repo, "attempts", "*", "*")); len(dirs) != 2 {
		t.Errorf("records = %v", dirs)
	}

	// A folder that cannot be used is said without its path.
	var said []string
	s.RecordActivity = func(line string) { said = append(said, line) }
	if err := os.RemoveAll(statepath.Path(repo, "attempts")); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(t.TempDir(), statepath.Path(repo, "attempts")); err != nil {
		t.Fatal(err)
	}
	r.saveGovernedOutput(s, req, started, governedOutput{stdout: "text\n", exitCode: &code})
	if len(said) != 1 || strings.Contains(said[0], repo) {
		t.Errorf("activity = %q", said)
	}
}

type acceptArtifacts struct{}

func (acceptArtifacts) RegisterArtifact(context.Context, model.Artifact) error { return nil }

// The output of a governed run outside an approved plan comes from its stored
// artifacts, and only from intact ones.
func TestGovernedArtifactOutput(t *testing.T) {
	r := &Runtime{}
	r.layout.Artifacts = t.TempDir()
	put := func(text string) model.Artifact {
		a, err := artifact.New(r.layout.Artifacts, acceptArtifacts{}).Put(t.Context(), model.ArtifactInput{ProjectID: "project", Kind: "report", SourceCommit: "commit", Data: strings.NewReader(text)})
		if err != nil {
			t.Fatal(err)
		}
		return a
	}
	result := RunResult{StdoutArtifact: put("words"), StderrArtifact: put("notes"), ExitStatus: 4}
	if out := r.artifactOutput(result); out.stdout != "words" || out.stderr != "notes" || *out.exitCode != 4 {
		t.Errorf("output = %+v", out)
	}
	result.StderrArtifact = result.StdoutArtifact
	if out := r.artifactOutput(result); out.stdout != "words" || out.stderr != "" {
		t.Errorf("identical streams = %+v", out)
	}
	if err := os.WriteFile(result.StdoutArtifact.Path, []byte("other"), 0o600); err != nil {
		t.Fatal(err)
	}
	if out := r.artifactOutput(result); out.stdout != "" {
		t.Errorf("a changed artifact was used: %q", out.stdout)
	}
}

// What the provider reported about the finished work is kept with a result that
// is handed in after a crash.
func TestSavedResultKeepsItsModelTime(t *testing.T) {
	tokens, ms := int64(900), int64(9000)
	saved := driver.RecoveredAttempt{Provider: "claude", Usage: execution.ProviderUsage{Reported: true, CompletionTokens: &tokens, ModelMs: &ms}}
	req := driver.Request{RunID: "run", Task: marshal.Task{PlanTaskID: "a"}}
	handin := marshal.HandIn{Mode: marshal.Native, Provider: "claude", RuntimeObserved: savedUsage(saved, req)}
	if u := MarshalTaskUsage(handin, "run", "a"); u.ModelMs == nil || *u.ModelMs != ms || u.CompletionTokens == nil || *u.CompletionTokens != tokens {
		t.Fatalf("usage = %+v", u)
	}
	saved.Usage = execution.ProviderUsage{}
	if got := savedUsage(saved, req); got != nil {
		t.Fatalf("a record of nothing: %+v", got)
	}
}

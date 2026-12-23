//go:build linux || darwin

package app

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/Zen1th53/marshal/internal/board/vm"
	"github.com/Zen1th53/marshal/internal/marshal"
	"github.com/Zen1th53/marshal/internal/marshal/driver"
	"github.com/Zen1th53/marshal/internal/statepath"
)

// cutOffAfterWorker is a run whose worker ended, with a hand-in that Marshal did not
// record before it died. unknown adds the output of a worker whose exit code
// nobody saw.
func cutOffAfterWorker(t *testing.T, script string, unknown bool) (*MarshalService, func() int) {
	t.Helper()
	s, repo := nativeFixture(t)
	if err := os.MkdirAll(statepath.Path(repo), 0o700); err != nil {
		t.Fatal(err)
	}
	native, launches := countedWorker(t, script)
	s.Drivers["worker"] = native
	approveNative(t, s)
	now := time.Now()
	if err := s.Store.StartManualAttempt(t.Context(), s.ProjectID, marshal.ManualAttempt{RequestID: "killed", RunID: "run", TaskID: "a",
		Stage: "build", Phase: "build", Started: now, Deadline: now.Add(time.Minute)}); err != nil {
		t.Fatal(err)
	}
	d, err := s.Dispatch(t.Context(), "run", "a", "write")
	if err != nil {
		t.Fatal(err)
	}
	<-d.Handle.Done()
	if unknown {
		run, err := s.Snapshot(t.Context(), "run")
		if err != nil {
			t.Fatal(err)
		}
		task := run.Tasks[0]
		dir := filepath.Join(s.Worktrees, taskArtifactID("run", task))
		task.Worker = "codex"
		time.Sleep(5 * time.Millisecond) // the records are ordered by the millisecond
		output := `{"type":"item.completed","item":{"id":"item_0","type":"agent_message","text":"words without an exit"}}` + "\n"
		if err := writeGovernedOutput(driver.Request{Repository: s.Repository, RunID: "run", Task: task, Worktree: dir}, time.Now(), governedOutput{stdout: output}); err != nil {
			t.Fatal(err)
		}
	}
	return s, launches
}

// A build that was cut off after its worker had finished names what the worker
// said last. Without a known end there are no such words.
func TestCutOffBuildNamesTheLastWordsOfItsWorker(t *testing.T) {
	for name, tc := range map[string]struct {
		script  string
		unknown bool
		words   string
	}{
		"finished":       {":", false, "its worker had finished; its last reply, not checked: synthetic reply"},
		"failed":         {"exit 3", false, "its worker had finished; its last reply, not checked: synthetic reply"},
		"exit not known": {":", true, ""},
	} {
		t.Run(name, func(t *testing.T) {
			s, _ := cutOffAfterWorker(t, tc.script, tc.unknown)
			if err := s.recoverManualAttempts(t.Context()); err != nil {
				t.Fatal(err)
			}
			attempts, err := s.Store.ManualAttempts(t.Context(), s.ProjectID, "run")
			if err != nil || len(attempts) != 1 || attempts[0].Outcome != marshal.ManualInterrupted {
				t.Fatalf("attempts %+v, %v", attempts, err)
			}
			if got := vm.CutOffAttempt(attempts[0], "").ReplyLine(); got != tc.words {
				t.Errorf("told %q, want %q", got, tc.words)
			}
			run, err := s.Snapshot(t.Context(), "run")
			if err != nil || run.Tasks[0].ResultCommit != "" || run.Tasks[0].State == marshal.HandedIn {
				t.Errorf("the build was taken as done: %+v, %v", run.Tasks[0], err)
			}
		})
	}
}

// Nobody saw how the worker ended. That is no success: its work is not handed in
// when the run goes on.
func TestWorkWithAnUnknownExitIsNotHandedIn(t *testing.T) {
	s, _ := cutOffAfterWorker(t, ":", true)
	run, err := s.Resume(t.Context(), "run")
	if err != nil {
		t.Fatal(err)
	}
	switch run.Tasks[0].State {
	case marshal.HandedIn, marshal.Accepted, marshal.Merged:
		t.Fatalf("an unknown exit was taken as success: %+v", run.Tasks[0])
	}
}

// The owner's Stop is saved the moment it is given, before the build has ended.
// A Stop for another run or another attempt changes nothing.
func TestStopIsSavedBeforeTheBuildEnds(t *testing.T) {
	r := architectureServerRuntime(t)
	ctx, _, finish, err := r.startManualAttempt(WithManualAttemptRequest(t.Context(), "build"), "run", "a", "build", time.Now().Add(time.Minute))
	if err != nil {
		t.Fatal(err)
	}
	outcome := func() string {
		t.Helper()
		attempts, err := r.store.ManualAttempts(t.Context(), r.ProjectID(), "run")
		if err != nil || len(attempts) != 1 || !attempts[0].Finished.IsZero() {
			t.Fatalf("attempts %+v, %v", attempts, err)
		}
		return attempts[0].Outcome
	}
	for _, other := range [][2]string{{"another run", "build"}, {"run", "another build"}} {
		if stopped, err := r.StopManualAttempt(t.Context(), other[0], other[1]); stopped || err != nil || outcome() != "" || ctx.Err() != nil {
			t.Fatalf("a Stop for %q stopped it: %v, %v, %q", other, stopped, err, outcome())
		}
	}
	if stopped, err := r.StopManualAttempt(t.Context(), "run", "build"); !stopped || err != nil {
		t.Fatalf("stop: %v, %v", stopped, err)
	}
	if got := outcome(); got != marshal.ManualStopped {
		t.Errorf("before the build ended it is saved as %q", got)
	}
	if cause := finish(); !errors.Is(cause, errManualAttemptStopped) || !strings.Contains(marshal.ManualStopped, cause.Error()) {
		t.Errorf("the build ended with %v", cause)
	}
}

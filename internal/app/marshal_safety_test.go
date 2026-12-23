//go:build !governed

package app

import (
	"sync/atomic"
	"testing"

	"github.com/Zen1th53/marshal/internal/marshal"
	"github.com/Zen1th53/marshal/internal/marshal/driver"
	"github.com/Zen1th53/marshal/internal/model"
	"github.com/Zen1th53/marshal/internal/store"
)

func safetyTestService(t *testing.T, run marshal.Run) *MarshalService {
	t.Helper()
	st, err := store.Open(t.Context(), ":memory:")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })
	if err := st.Migrate(t.Context()); err != nil {
		t.Fatal(err)
	}
	s := &MarshalService{Store: st, ProjectID: "project", Repository: "."}
	if err := st.InitProject(t.Context(), model.Project{ID: s.ProjectID, Repository: "repo", DefaultBranch: "main", PackVersion: "test"}); err != nil {
		t.Fatal(err)
	}
	run.PlanID, run.PlanVersion = "plan", 1
	run.Settings = marshal.DefaultSettings()
	run.Settings.WorkMode = marshal.WorkModeAuto
	if _, err := st.SetMarshalRun(t.Context(), s.ProjectID, "run", run, 0); err != nil {
		t.Fatal(err)
	}
	return s
}

func TestSafetyPausesBeforeThirdAutomaticRetry(t *testing.T) {
	task := marshal.Task{PlanTaskID: "T01", State: marshal.Returned}
	s := safetyTestService(t, marshal.Run{State: marshal.Reviewing, Tasks: []marshal.Task{task}})
	ctx := t.Context()
	for range 2 {
		run, rev, err := s.load(ctx, "run")
		if err != nil {
			t.Fatal(err)
		}
		if err = s.checkFreshRetry(ctx, "run", run, rev, 0); err != nil {
			t.Fatalf("allowed retry refused: %v", err)
		}
		recordFreshRetry(&run.Tasks[0])
		if err = s.save(ctx, "run", run, rev); err != nil {
			t.Fatal(err)
		}
	}
	dispatch, err := s.Dispatch(ctx, "run", "T01", "")
	if err == nil || dispatch.Handle != nil {
		t.Fatalf("third retry was admitted: %v", err)
	}
	run, err := s.Snapshot(ctx, "run")
	if err != nil {
		t.Fatal(err)
	}
	if run.State != marshal.AwaitingUser || run.Pause == nil || run.Pause.Code != marshal.CodeRetriesUsed || run.Pause.TaskID != "T01" {
		t.Fatalf("want retries-used safety pause, got %+v (dispatch: %v)", run.Pause, err)
	}
	if got := run.Tasks[0]; got.AutomaticFreshRetries != 2 || got.State != marshal.Returned || run.Operation != nil {
		t.Fatalf("third automatic retry changed the task: %+v", got)
	}
}

type safetyTestDriver struct {
	driver.Driver
	cancelled atomic.Int32
}

func (d *safetyTestDriver) Cancel(*driver.Handle) error {
	d.cancelled.Add(1)
	return nil
}

func TestRecoveryPublishesFreshRetryPause(t *testing.T) {
	ctx := t.Context()
	s, _ := marshalFixture(t, 1)
	if _, err := s.StartPlanning(ctx, "run", "write", marshal.Budget{}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Approve(ctx, "run"); err != nil {
		t.Fatal(err)
	}
	run, rev, err := s.load(ctx, "run")
	if err != nil {
		t.Fatal(err)
	}
	run.Settings.WorkMode = marshal.WorkModeAuto
	run.State = marshal.Dispatching
	run.Tasks[0].State = marshal.Dispatched
	run.Tasks[0].AutomaticFreshRetries = 2
	if err = s.save(ctx, "run", run, rev); err != nil {
		t.Fatal(err)
	}
	run, err = s.Resume(ctx, "run")
	if err == nil || run.State != marshal.AwaitingUser || run.Pause == nil || run.Pause.Code != marshal.CodeRetriesUsed || run.Pause.TaskID != "a" {
		t.Fatalf("resume did not return the saved safety decision: %s %+v %v", run.State, run.Pause, err)
	}
	fixture := *s
	s.runtime = requiredProcess05TestRuntime(t, &fixture)
	ctx = requiredTestOwnerContext(t, s.runtime, ctx)
	run, err = s.Resume(ctx, "run")
	if err != nil || run.Pause != nil || run.Tasks[0].State != marshal.Returned || run.Tasks[0].InterruptedRetry != model.LostSession {
		t.Fatalf("owner retry: %s %+v %v", run.State, run.Pause, err)
	}
}

// A start that Marshal's own end cut off uses up no automatic retry, but the
// third in a row waits for the owner. A stop by the owner begins the count anew.
func TestThreeCutOffStartsWaitForTheOwner(t *testing.T) {
	s := safetyTestService(t, marshal.Run{State: marshal.Dispatching, Tasks: []marshal.Task{{PlanTaskID: "T01", State: marshal.Dispatched}}})
	ctx := t.Context()
	for n, how := range []stoppedAttempt{attemptCrashed, attemptCrashed, attemptCutOff, attemptCrashed, attemptCrashedGoesOn, attemptCrashedGoesOn} {
		run, rev, err := s.load(ctx, "run")
		if err != nil {
			t.Fatal(err)
		}
		if err = s.restartStoppedTask(ctx, "run", run, rev, 0, how); err != nil {
			t.Fatal(err)
		}
		if run, rev, err = s.load(ctx, "run"); err != nil {
			t.Fatal(err)
		}
		if run.Tasks[0].AutomaticFreshRetries != 0 {
			t.Fatal("a cut-off start used up an automatic retry")
		}
		if n < 5 {
			if run.Pause != nil {
				t.Fatalf("start %d already waits for the owner: %+v", n+1, run.Pause)
			}
			run.State, run.Tasks[0].State = marshal.Dispatching, marshal.Dispatched
			if err = s.save(ctx, "run", run, rev); err != nil {
				t.Fatal(err)
			}
			continue
		}
		if run.State != marshal.AwaitingUser || !run.Pause.SafetyDecision() || run.Pause.DisplayReason() != run.Pause.CutOffStartReason() {
			t.Fatalf("the third cut-off start does not wait for the owner: %s %+v", run.State, run.Pause)
		}
	}
}

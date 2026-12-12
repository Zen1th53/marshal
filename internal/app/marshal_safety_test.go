//go:build !governed

package app

import (
	"context"
	"sync/atomic"
	"testing"
	"time"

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

func TestSafetyWallTimePausesWithoutStoppingWorker(t *testing.T) {
	s := safetyTestService(t, marshal.Run{
		State: marshal.Dispatching, GoalWallStarted: time.Now().Add(-8*time.Hour + 150*time.Millisecond),
		Tasks: []marshal.Task{{PlanTaskID: "T01", State: marshal.Dispatched}},
	})
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	d := &safetyTestDriver{}
	handle := driver.NewHandle(driver.Request{})
	published := make(chan marshal.Run, 1)
	collectDone := make(chan error, 1)
	go func() {
		collectDone <- s.collectBatchCommands(ctx, "run", []MarshalDispatch{{TaskID: "T01", Driver: d, Handle: handle}},
			func(marshal.Run) {}, func() (marshal.Run, error) {
				run, err := s.Snapshot(ctx, "run")
				select {
				case published <- run:
				default:
				}
				return run, err
			}, false, nil)
	}()
	var run marshal.Run
	select {
	case run = <-published:
	case <-time.After(5 * time.Second):
		t.Fatal("wall-time pause was not published while waiting on the worker")
	}
	if run.State != marshal.AwaitingUser || run.Pause == nil || run.Pause.Code != marshal.CodeWallTime || run.Pause.NoticeID == "" {
		t.Fatalf("want a wall-time pause, got %+v", run.Pause)
	}
	if run.Tasks[0].State != marshal.Dispatched || ctx.Err() != nil || d.cancelled.Load() != 0 {
		t.Fatal("wall-time pause stopped a worker")
	}
	select {
	case <-handle.Done():
		t.Fatal("wall-time pause completed the worker")
	case <-collectDone:
		t.Fatal("wall-time pause ended collection")
	default:
	}
	if paused, err := s.checkGoalWallTime(ctx, "run"); paused || err != nil {
		t.Fatalf("wall-time pause was repeated: %v, %v", paused, err)
	}
	notices, err := s.Store.PendingNotices(ctx, s.ProjectID, "run", 10)
	if err != nil || len(notices) != 1 || notices[0].EventID != run.Pause.NoticeID {
		t.Fatalf("want one owner notice, got %+v, %v", notices, err)
	}
	cancel()
	<-collectDone
}

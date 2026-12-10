package app

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/Zen1th53/marshal/internal/marshal"
	"github.com/Zen1th53/marshal/internal/marshal/driver"
)

func manualTaskWallOrder(t *testing.T, seconds int64) (context.Context, *Runtime, *MarshalService, ManualOrderResult) {
	t.Helper()
	ctx, r, s := manualOrderRuntime(t)
	settings := marshal.DefaultSettings()
	settings.WorkMode = marshal.WorkModeManual
	settings.Budget.WallTime.Task = seconds
	if _, _, err := r.Store().CommitMarshalSettings(ctx, r.ProjectID(), settings, 0, "owner"); err != nil {
		t.Fatal(err)
	}
	order, err := r.ManualOrder(ctx, s, CommandEnvelope{
		ProjectID: r.ProjectIdentity(), SessionID: "session", TargetID: "GOAL-task-wall", IdempotencyKey: "task-wall",
	}, "", "task-wall", manualOrderFor("order-1"))
	if err != nil {
		t.Fatal(err)
	}
	return ctx, r, s, order
}

func buildManualTaskWallOrder(t *testing.T, ctx context.Context, r *Runtime, s *MarshalService, order ManualOrderResult) error {
	t.Helper()
	row, err := s.Store.GetMarshalRun(ctx, s.ProjectID, order.RunID)
	if err != nil {
		t.Fatal(err)
	}
	_, err = r.ManualRunStage(ctx, s, order.RunID, row.Revision, "build", order.TaskID)
	return err
}

func TestManualTaskWallCeilingCountsOneBuild(t *testing.T) {
	ctx, r, s, order := manualTaskWallOrder(t, 2)
	build := func() error {
		return buildManualTaskWallOrder(t, ctx, r, s, order)
	}
	s.ProjectContext = func(ctx context.Context, _, _ string) (string, error) {
		<-ctx.Done()
		return "", ctx.Err()
	}
	if err := build(); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("first build = %v", err)
	}
	if !marshal.ManualSafeguardsOptional {
		if err := build(); err == nil || !strings.Contains(err.Error(), marshal.TaskWallCeilingReached) {
			t.Fatalf("governed retry after spending the task ceiling = %v", err)
		}
		return
	}

	paused, err := s.Snapshot(ctx, order.RunID)
	if err != nil || !paused.ManualTaskWallPaused() || paused.Pause.ResumeState == "" {
		t.Fatalf("task ceiling pause = %+v, %v", paused.Pause, err)
	}
	if err := build(); err == nil || !strings.Contains(err.Error(), marshal.TaskWallCeilingReached) {
		t.Fatalf("build while paused = %v", err)
	}
	if resumed, err := s.Resume(ctx, order.RunID); err != nil || resumed.Pause != nil || resumed.State != paused.Pause.ResumeState {
		t.Fatalf("resume = %s, %+v, %v", resumed.State, resumed.Pause, err)
	}
	s.ProjectContext = nil
	if err := build(); err != nil {
		t.Fatalf("second build after the first used its full allowance = %v", err)
	}
	run, err := s.Snapshot(ctx, order.RunID)
	if err != nil || run.Tasks[0].State != marshal.HandedIn {
		t.Fatalf("second build did not hand in: %+v, %v", run, err)
	}
}

func TestManualBuildRetryAfterGitIdentityRefreshesLimits(t *testing.T) {
	ctx, r, s, order := manualTaskWallOrder(t, 0)
	clearGitIdentity(t, r.ProjectRoot())
	if err := buildManualTaskWallOrder(t, ctx, r, s, order); err == nil || !strings.Contains(err.Error(), "user.name") {
		t.Fatalf("build with missing Git identity = %v", err)
	}
	paused, err := s.Snapshot(ctx, order.RunID)
	if err != nil || paused.Pause == nil || paused.Pause.Code != marshal.CodeGitIdentity {
		t.Fatalf("Git identity pause = %+v, %v", paused.Pause, err)
	}
	settings, err := r.Store().GetMarshalSettings(ctx, r.ProjectID())
	if err != nil {
		t.Fatal(err)
	}
	settings.Value.Budget.WallTime.Task = 30
	if _, _, err := r.Store().CommitMarshalSettings(ctx, r.ProjectID(), settings.Value, settings.Revision, "owner"); err != nil {
		t.Fatal(err)
	}
	marshalGit(t, r.ProjectRoot(), "config", "user.name", "Owner")
	marshalGit(t, r.ProjectRoot(), "config", "user.email", "owner@example.invalid")
	if err := buildManualTaskWallOrder(t, ctx, r, s, order); err != nil {
		t.Fatalf("build after fixing Git identity = %v", err)
	}
	run, err := s.Snapshot(ctx, order.RunID)
	want := int64(0)
	if marshal.ManualSafeguardsOptional {
		want = 30
	}
	if err != nil || run.Pause != nil || run.Tasks[0].State != marshal.HandedIn || run.Settings.Budget.WallTime.Task != want {
		t.Fatalf("build after Git identity pause = %s, pause %+v, ceiling %d, error %v", run.State, run.Pause, run.Settings.Budget.WallTime.Task, err)
	}
	if marshal.ManualSafeguardsOptional {
		attempts, err := s.Store.ManualAttempts(ctx, s.ProjectID, order.RunID)
		if err != nil || len(attempts) != 2 {
			t.Fatalf("attempts = %+v, %v", attempts, err)
		}
		for _, a := range attempts {
			if a.Outcome == "completed" {
				if allowance := a.Deadline.Sub(a.Started); allowance < 29*time.Second || allowance > 30*time.Second {
					t.Fatalf("retry deadline = %s after start", allowance)
				}
				return
			}
		}
		t.Fatalf("retry did not complete: %+v", attempts)
	}
}

func TestManualBuildAppliesLiveGlobalCapUnderContention(t *testing.T) {
	settings := marshal.DefaultSettings()
	settings.WorkMode = marshal.WorkModeManual
	lowered := settings
	if err := json.Unmarshal([]byte(`{"GlobalCap":1}`), &lowered); err != nil {
		t.Fatal(err)
	}
	if !marshal.ManualSafeguardsOptional {
		_, oldCap := marshal.EffectiveWorkerLimits(settings)
		if _, cap := marshal.EffectiveWorkerLimits(lowered); cap != oldCap {
			t.Fatalf("governed cap changed from %d to %d", oldCap, cap)
		}
		return
	}
	ctx, r, s := manualOrderRuntime(t)
	ctx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	settingsRev, _, err := r.Store().CommitMarshalSettings(ctx, s.ProjectID, settings, 0, "owner")
	if err != nil {
		t.Fatal(err)
	}
	goal, err := r.CommandCreateGoal(ctx, CommandEnvelope{
		ProjectID: r.ProjectIdentity(), SessionID: "session", TargetID: "GOAL-cap", IdempotencyKey: "cap",
	}, "Write two files")
	if err != nil {
		t.Fatal(err)
	}
	fakeWorkerOnPath(t, "codex")
	proposal, err := json.Marshal(map[string]any{
		"goal_id": goal.ID, "goal_revision": goal.Revision,
		"draft": json.RawMessage(`{"tasks":[
			{"id":"a","title":"write a.txt","criteria":["a.txt exists"],"paths":["a.txt"],"worker":"codex","mode":"native","checks":[{"command":"test -f a.txt","criteria":["a.txt exists"]}]},
			{"id":"b","title":"write b.txt","criteria":["b.txt exists"],"paths":["b.txt"],"worker":"codex","mode":"native","checks":[{"command":"test -f b.txt","criteria":["b.txt exists"]}]}
		]}`),
	})
	if err != nil {
		t.Fatal(err)
	}
	s.ApprovalActor = func(context.Context, string, string) (string, error) { return "owner", nil }
	runID, _, err := r.ManualTasks(ctx, s, "cap", goal, "", proposal)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.Approve(ctx, runID); err != nil {
		t.Fatal(err)
	}

	started, release := make(chan struct{}), make(chan struct{})
	worker := s.Drivers["worker"].(manualTestWorker)
	runWorker := worker.Run
	worker.Run = func(ctx context.Context, req driver.Request) ([]marshal.CommandRecord, error) {
		if req.Task.PlanTaskID == "a" {
			close(started)
			select {
			case <-release:
			case <-ctx.Done():
				return nil, ctx.Err()
			}
		}
		return runWorker(ctx, req)
	}
	s.Drivers["codex"] = worker
	build := func(taskID string) error {
		_, rev, err := s.load(ctx, runID)
		if err != nil {
			return err
		}
		_, err = r.ManualRunStage(ctx, s, runID, rev, "build", taskID)
		return err
	}
	done := make(chan error, 1)
	go func() {
		defer close(done)
		done <- build("a")
	}()
	defer func() {
		cancel()
		<-done
	}()
	select {
	case <-started:
	case err := <-done:
		t.Fatalf("first build finished before the worker started: %v", err)
	case <-ctx.Done():
		t.Fatal(ctx.Err())
	}
	if _, _, err := r.Store().CommitMarshalSettings(ctx, s.ProjectID, lowered, settingsRev, "owner"); err != nil {
		t.Fatal(err)
	}
	err = build("b")
	var admission *DispatchAdmissionError
	if !errors.As(err, &admission) || admission.Admission.Code != AdmissionCapacity ||
		admission.Admission.EffectiveCap != 1 || !strings.Contains(admission.Admission.Reason, "global worker cap") {
		t.Fatalf("build with a busy slot and the new cap = %v", err)
	}
	close(release)
	if err := <-done; err != nil {
		t.Fatal(err)
	}
	if err := build("b"); err != nil {
		t.Fatalf("build after the worker slot was freed = %v", err)
	}
	run, err := s.Snapshot(ctx, runID)
	if err != nil {
		t.Fatal(err)
	}
	if run.Tasks[1].State != marshal.HandedIn {
		t.Fatalf("second task state after building = %s, want handed in", run.Tasks[1].State)
	}
}

func TestManualTaskWallTimeoutHidesWorktree(t *testing.T) {
	ctx, r, s, order := manualTaskWallOrder(t, 2)
	worktrees := make(chan string, 1)
	for provider, d := range s.Drivers {
		worker := d.(manualTestWorker)
		worker.Run = func(ctx context.Context, req driver.Request) ([]marshal.CommandRecord, error) {
			if err := os.WriteFile(filepath.Join(req.Worktree, order.TaskID+".txt"), []byte("unfinished\n"), 0600); err != nil {
				return nil, err
			}
			worktrees <- req.Worktree
			<-ctx.Done()
			return nil, ctx.Err()
		}
		s.Drivers[provider] = worker
	}
	err := buildManualTaskWallOrder(t, ctx, r, s, order)
	var timeout *ManualBuildTimeoutError
	if !errors.As(err, &timeout) {
		t.Fatalf("build timeout = %v", err)
	}
	select {
	case path := <-worktrees:
		if marshal.ManualSafeguardsOptional {
			if !timeout.TaskWallCeiling || strings.Contains(err.Error(), path) || !strings.Contains(err.Error(), "continue from the unfinished work") {
				t.Fatalf("task wall timeout message = %q", err)
			}
			run, err := s.Snapshot(ctx, order.RunID)
			if err != nil || run.Tasks[0].KeptWork != path {
				t.Fatalf("unfinished work was not kept: %+v, %v", run.Tasks, err)
			}
		} else if timeout.TaskWallCeiling {
			t.Fatalf("governed timeout used standalone Manual wording: %v", err)
		}
	default:
		t.Fatal("worker did not edit its worktree before timing out")
	}
}

//go:build !governed

package app

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/Zen1th53/marshal/internal/execution"
	"github.com/Zen1th53/marshal/internal/marshal"
	"github.com/Zen1th53/marshal/internal/marshal/driver"
)

func laneAdmissionFixture(t *testing.T) *MarshalService {
	t.Helper()
	s, _, _ := parallelWaitFixture(t, 2)
	goal := planGoal()
	goal.ID, goal.ProjectID = "GOAL-test", s.ProjectID
	if err := s.Store.SaveGoalContract(t.Context(), goal, 0); err != nil {
		t.Fatal(err)
	}
	setCrossReview(s, marshal.VerdictAccept)
	return s
}

// A dispatch refused while opening its task lane (no worker ran) is not a
// return: a retry-safe refusal is retried once by itself, then the task
// escalates with the refusal, spends no rework and is not relaunched again
// until the operator retries it. Bug #28: an orphan lane left
// RUNNING by a restart made every attempt refuse in seconds and burned the
// whole rework limit.
func TestExtremeLaneAdmissionRefusalEscalatesWithoutSpendingRework(t *testing.T) {
	s := laneAdmissionFixture(t)
	var mu sync.Mutex
	launches := map[string]int{}
	refuse := true
	s.Drivers["worker"] = driver.Governed{Provider: "test", Run: func(_ context.Context, req driver.Request) ([]marshal.CommandRecord, error) {
		id := req.Task.PlanTaskID
		mu.Lock()
		launches[id]++
		blocked := id == "b" && refuse
		mu.Unlock()
		if blocked {
			return nil, fmt.Errorf("worker failed: %w: previous task lane attempt is RUNNING", execution.ErrRunBlocked)
		}
		return nil, os.WriteFile(filepath.Join(req.Worktree, id+".txt"), []byte("done\n"), 0600)
	}}
	brief := func(marshal.Task, BriefContext) string { return "brief" }
	run, _ := s.Execute(t.Context(), "par", brief, nil)
	for i := 0; i < 4 && run.Pause == nil; i++ {
		run, _ = s.Execute(t.Context(), "par", brief, nil)
	}
	run, _, err := s.load(t.Context(), "par")
	if err != nil {
		t.Fatal(err)
	}
	b := run.Tasks[taskIndex(run, "b")]
	if b.State != marshal.Escalated || !strings.HasPrefix(b.EscalationReason, laneAdmissionEscalation) {
		t.Fatalf("refused task ended %s (%q), want escalated with the refusal", b.State, b.EscalationReason)
	}
	if n := taskReturns(b) - b.LaneReworkBase; n != 0 {
		t.Fatalf("a lane refusal spent %d rework", n)
	}
	// The sibling lane may still be merging; the pause holds the run either way.
	if run.Pause == nil || run.Pause.Code != marshal.CodeLaneAdmission || run.Pause.Action != marshal.PauseRetryTask || run.Pause.TaskID != "b" || run.Pause.Reason != "b couldn't start because lane admission found a mismatch." || !strings.Contains(run.Pause.Detail, "previous task lane attempt is RUNNING") {
		t.Fatalf("run was not paused for the refusal: %s %+v", run.State, run.Pause)
	}
	mu.Lock()
	if launches["b"] != 2 {
		mu.Unlock()
		t.Fatalf("refused task was launched %d times, want 2 (one retry by itself)", launches["b"])
	}
	refuse = false
	mu.Unlock()
	if err = s.RetryTask(t.Context(), "par", "b", true); err != nil {
		t.Fatalf("an escalated lane refusal cannot be retried: %v", err)
	}
	run, err = s.Execute(t.Context(), "par", brief, nil)
	for i := 0; err == nil && i < 4; i++ {
		if task := run.Tasks[taskIndex(run, "b")]; task.State == marshal.Merged {
			break
		}
		run, err = s.Execute(t.Context(), "par", brief, nil)
	}
	if err != nil && !errors.Is(err, ErrOwnerDeliveryRequired) {
		t.Fatal(err)
	}
	if task := run.Tasks[taskIndex(run, "b")]; task.State != marshal.Merged {
		t.Fatalf("retried task ended %s", task.State)
	}
}

func TestTaskLaneAdmissionRefusalMatchesOnlyLaneRefusals(t *testing.T) {
	for _, tc := range []struct {
		err  error
		want bool
	}{
		{fmt.Errorf("%w: task lane rework is out of order", execution.ErrRunConflict), true},
		{fmt.Errorf("x: %w", fmt.Errorf("%w: previous task lane attempt is RUNNING", execution.ErrRunBlocked)), true},
		{fmt.Errorf("worker failed: execution run blocked: orphan task lane requires explicit reconciliation"), true},
		{fmt.Errorf("%w: parent model-call budget exhausted", execution.ErrRunBlocked), false},
		{fmt.Errorf("run failed: one or more tasks failed"), false},
		{nil, false},
	} {
		if got := isTaskLaneAdmissionRefusal(tc.err); got != tc.want {
			t.Errorf("%v: got %v want %v", tc.err, got, tc.want)
		}
	}
}

// A lane refused because a restart interrupted the task's earlier attempt is
// not a workspace mismatch. When Marshal closes that attempt the task starts
// again in its next lane at once, uncounted, and Activity says why; when it
// cannot close it the pause says the attempt was interrupted, with the raw
// refusal kept in the detail.
func TestExtremeOrphanLaneRefusalSaysTheAttemptWasInterrupted(t *testing.T) {
	orphanErr := fmt.Errorf("worker failed: %w: orphan task lane requires explicit reconciliation", execution.ErrRunBlocked)
	for _, closes := range []bool{true, false} {
		t.Run(fmt.Sprint("closes=", closes), func(t *testing.T) {
			s := laneAdmissionFixture(t)
			var mu sync.Mutex
			launches := map[string]int{}
			bases := []int{}
			var activity []string
			s.RecordActivity = func(line string) { mu.Lock(); activity = append(activity, line); mu.Unlock() }
			s.process05CloseOrphanLane = func(_ context.Context, _ marshal.Run, task marshal.Task) error {
				mu.Lock()
				defer mu.Unlock()
				bases = append(bases, task.LaneReworkBase)
				if !closes {
					return fmt.Errorf("%w: task lane is still executing", execution.ErrRunBlocked)
				}
				return nil
			}
			s.Drivers["worker"] = driver.Governed{Provider: "test", Run: func(_ context.Context, req driver.Request) ([]marshal.CommandRecord, error) {
				id := req.Task.PlanTaskID
				mu.Lock()
				launches[id]++
				first := launches[id] == 1
				mu.Unlock()
				if id == "b" && first {
					return nil, orphanErr
				}
				return nil, os.WriteFile(filepath.Join(req.Worktree, id+".txt"), []byte("done\n"), 0600)
			}}
			brief := func(marshal.Task, BriefContext) string { return "brief" }
			var run marshal.Run
			for i := 0; i < 6; i++ {
				run, _ = s.Execute(t.Context(), "par", brief, nil)
				if run.Pause != nil || run.Tasks[taskIndex(run, "b")].State == marshal.Merged {
					break
				}
			}
			run, _, err := s.load(t.Context(), "par")
			if err != nil {
				t.Fatal(err)
			}
			b := run.Tasks[taskIndex(run, "b")]
			mu.Lock()
			defer mu.Unlock()
			if len(bases) != 1 || bases[0] != 0 {
				t.Fatalf("Marshal tried to close the interrupted attempt %v times", bases)
			}
			if closes {
				if run.Pause != nil || b.State != marshal.Merged || launches["b"] != 2 || b.LaneReworkBase != 1 || taskReturns(b)-b.LaneReworkBase != 0 {
					t.Fatalf("closed attempt did not restart the task: %s %+v launches=%d base=%d", b.State, run.Pause, launches["b"], b.LaneReworkBase)
				}
				want := "b: its earlier attempt was interrupted; Marshal closed it and will start the task again."
				if title := strings.TrimSpace(b.Title); title != "" {
					want = title + ": its earlier attempt was interrupted; Marshal closed it and will start the task again."
				}
				if !strings.Contains(strings.Join(activity, "\n"), want) {
					t.Fatalf("activity %q lacks %q", activity, want)
				}
				return
			}
			if b.State != marshal.Escalated || launches["b"] != 1 {
				t.Fatalf("unclosed attempt: %s launches=%d", b.State, launches["b"])
			}
			if run.Pause == nil || run.Pause.Reason != "A task's earlier attempt was interrupted, and Marshal couldn't close it. Nothing new ran." || strings.Contains(run.Pause.Reason, "workspace") {
				t.Fatalf("pause words: %+v", run.Pause)
			}
			if !strings.Contains(run.Pause.Detail, "orphan task lane requires explicit reconciliation") || !strings.Contains(run.Pause.Detail, "task lane is still executing") {
				t.Fatalf("pause detail lost the raw refusal: %q", run.Pause.Detail)
			}
		})
	}
}

// A lane refused because its durable binding conflicts (production: rv06
// reassigned to another worker, "durable task lane binding differs") cannot
// go away by itself, so it is not retried: the task escalates once, the run's
// lifecycle operation is cleared and Execute returns paused for the person
// instead of holding the Marshal busy. Retried by the operator, it runs.
func TestExtremeLaneBindingConflictEscalatesAndReleasesTheRun(t *testing.T) {
	s := laneAdmissionFixture(t)
	var mu sync.Mutex
	launches := map[string]int{}
	refuse := true
	s.Drivers["worker"] = driver.Governed{Provider: "test", Run: func(_ context.Context, req driver.Request) ([]marshal.CommandRecord, error) {
		id := req.Task.PlanTaskID
		mu.Lock()
		launches[id]++
		blocked := id == "b" && refuse
		mu.Unlock()
		if blocked {
			return nil, fmt.Errorf("worker failed: %w: durable task lane binding differs", execution.ErrRunConflict)
		}
		return nil, os.WriteFile(filepath.Join(req.Worktree, id+".txt"), []byte("done\n"), 0600)
	}}
	brief := func(marshal.Task, BriefContext) string { return "brief" }
	ctx, cancel := context.WithTimeout(t.Context(), time.Minute)
	defer cancel()
	run, _ := s.Execute(ctx, "par", brief, nil)
	for i := 0; i < 4 && run.Pause == nil && ctx.Err() == nil; i++ {
		run, _ = s.Execute(ctx, "par", brief, nil)
	}
	if ctx.Err() != nil {
		t.Fatal("Execute did not return after the lane refusal: the Marshal stayed busy")
	}
	run, _, err := s.load(t.Context(), "par")
	if err != nil {
		t.Fatal(err)
	}
	b := run.Tasks[taskIndex(run, "b")]
	if b.State != marshal.Escalated || !strings.Contains(b.EscalationReason, "durable task lane binding differs") {
		t.Fatalf("refused task ended %s (%q), want escalated with the refusal", b.State, b.EscalationReason)
	}
	if run.Operation != nil {
		t.Fatalf("the refused launch left its lifecycle operation set: %+v", run.Operation)
	}
	if run.Pause == nil || run.Pause.Action != marshal.PauseRetryTask || run.Pause.TaskID != "b" {
		t.Fatalf("run was not paused for the operator's retry: %s %+v", run.State, run.Pause)
	}
	mu.Lock()
	if launches["b"] != 1 {
		mu.Unlock()
		t.Fatalf("a binding conflict was launched %d times, want 1 (not retried by itself)", launches["b"])
	}
	refuse = false
	mu.Unlock()
	if err = s.RetryTask(t.Context(), "par", "b", true); err != nil {
		t.Fatalf("an escalated binding conflict cannot be retried: %v", err)
	}
	run, err = s.Execute(ctx, "par", brief, nil)
	for i := 0; err == nil && i < 4 && run.Tasks[taskIndex(run, "b")].State != marshal.Merged; i++ {
		run, err = s.Execute(ctx, "par", brief, nil)
	}
	if err != nil && !errors.Is(err, ErrOwnerDeliveryRequired) {
		t.Fatal(err)
	}
	if task := run.Tasks[taskIndex(run, "b")]; task.State != marshal.Merged {
		t.Fatalf("retried task ended %s", task.State)
	}
}

func TestDependencyReturnAtFreshRetryLimit(t *testing.T) {
	ctx := t.Context()
	s := laneAdmissionFixture(t)
	run, rev, err := s.load(ctx, "par")
	if err != nil {
		t.Fatal(err)
	}
	b := &run.Tasks[taskIndex(run, "b")]
	b.State = marshal.Dispatched
	run.State = marshal.Dispatching
	if err := s.save(ctx, "par", run, rev); err != nil {
		t.Fatal(err)
	}
	b.State = marshal.Returned
	b.WaitForTask = "a"
	b.DependencyReturns = 1
	b.AutomaticFreshRetries = freshRetryLimit(run.Settings)
	run.State = marshal.Reviewing
	if err := s.save(ctx, "par", run, rev+1); err != nil {
		t.Fatal(err)
	}
	result, err := s.Execute(ctx, "par", func(marshal.Task, BriefContext) string { return "write files" }, nil)
	if err != nil && !errors.Is(err, ErrOwnerDeliveryRequired) {
		t.Fatal(err)
	}
	docs := result.Tasks[taskIndex(result, "b")]
	if docs.State != marshal.Merged || docs.WaitForTask != "" || docs.AutomaticFreshRetries != b.AutomaticFreshRetries {
		t.Fatalf("dependency retry: %s, waits for %q, retries %d, pause %+v", docs.State, docs.WaitForTask, docs.AutomaticFreshRetries, result.Pause)
	}
}

func TestFinalFixLaneMismatchRequiresAmendment(t *testing.T) {
	s, _, _ := parallelWaitFixture(t, 1)
	run, rev, err := s.load(t.Context(), "par")
	if err != nil {
		t.Fatal(err)
	}
	run.FinalFixTask = run.Tasks[0].PlanTaskID
	if err := s.save(t.Context(), "par", run, rev); err != nil {
		t.Fatal(err)
	}
	s.Drivers["worker"] = driver.Governed{Provider: "test", Run: func(context.Context, driver.Request) ([]marshal.CommandRecord, error) {
		return nil, fmt.Errorf("%w: provider switch requires the current task lane parent", execution.ErrRunConflict)
	}}
	run = executeUntil(t, s, "par", func(run marshal.Run) bool { return run.Pause != nil })
	if !CanUseAmendedPlan(run) || run.Pause.Action != marshal.PauseUsePlan || !strings.Contains(strings.Join(run.Pause.Resolutions, " "), "amend") || !strings.Contains(run.Pause.Detail, "current task lane parent") {
		t.Fatalf("same dispatch would repeat: %+v", run.Pause)
	}
}

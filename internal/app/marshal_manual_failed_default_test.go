//go:build governed

package app

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/Zen1th53/marshal/internal/execution"
	"github.com/Zen1th53/marshal/internal/marshal"
	"github.com/Zen1th53/marshal/internal/marshal/driver"
	"github.com/Zen1th53/marshal/internal/plan"
	"github.com/Zen1th53/marshal/internal/projectid"
)

const failedBuildRun, failedBuildTask = "run", "fix"

var errPipesHeldOpen = errors.New("run Codex process: wait for worker process: exec: WaitDelay expired before I/O complete")

// failedBuildFixture is a governed Manual run whose worker is the harness
// given by the test. Everything above the worker process is the product's own
// path: owner order, execution approval, dispatch, collection, settlement.
type failedBuildFixture struct {
	t    *testing.T
	ctx  context.Context
	root string
	r    *Runtime
	s    *MarshalService
}

func newFailedBuildFixture(t *testing.T, work func(task execution.TaskExecution, dir string) (execution.TaskResult, error), more ...plan.Task) *failedBuildFixture {
	t.Helper()
	ctx := t.Context()
	root := runtimeRepo(t).Path()
	if _, err := Bootstrap(ctx, root); err != nil {
		t.Fatal(err)
	}
	f := &failedBuildFixture{t: t, root: root}
	installFixtureCLI(t, "codex", "")
	f.open(work)
	settings := marshal.DefaultSettings()
	settings.WorkMode = marshal.WorkModeManual
	if _, _, err := f.r.Store().CommitMarshalSettings(ctx, f.r.ProjectID(), settings, 0, "owner"); err != nil {
		t.Fatal(err)
	}
	goal := planGoal()
	goal.ProjectID = f.r.ProjectIdentity()
	if err := f.r.Store().SaveGoalContract(f.ctx, goal, 0); err != nil {
		t.Fatal(err)
	}
	base := planCreateRequest()
	base.Tasks = append(base.Tasks, more...)
	req := requiredProcess05PlanRequest(base)
	req.ProjectID = projectid.ID(goal.ProjectID)
	p, err := f.r.Plans().Create(f.ctx, req)
	if err != nil {
		t.Fatal(err)
	}
	p.Checks = map[string][]string{failedBuildTask: {"grep -q fixed README.md"}}
	for _, task := range more {
		p.Checks[task.ID] = []string{"test -f " + task.Paths[0]}
	}
	if err := f.r.Store().SavePlan(f.ctx, p, p.Version); err != nil {
		t.Fatal(err)
	}
	if _, err := f.r.Plans().Approve(f.ctx, req.ProjectID); err != nil {
		t.Fatal(err)
	}
	if _, err := f.s.BindApprovedPlan(f.ctx, failedBuildRun); err != nil {
		t.Fatal(err)
	}
	return f
}

// open starts (or restarts) Marshal on the project.
func (f *failedBuildFixture) open(work func(task execution.TaskExecution, dir string) (execution.TaskResult, error)) {
	f.t.Helper()
	if f.r != nil {
		if err := f.r.Close(); err != nil {
			f.t.Fatal(err)
		}
	}
	r, err := Open(f.t.Context(), f.root)
	if err != nil {
		f.t.Fatal(err)
	}
	f.t.Cleanup(func() { _ = r.Close() })
	owner, err := r.OpenLocalControl(f.t.Context())
	if err != nil {
		f.t.Fatal(err)
	}
	f.r, f.ctx, f.s = r, owner.Context(f.t.Context()), r.Marshal()
	fixture, _ := marshalFixture(f.t, 1)
	f.s.GateState, f.s.GovernedCheck = fixture.GateState, fixtureCheckRunner
	f.s.ModelProvider, f.s.InstalledVersion = "codex", installedCLIVersion
	strongFixtureProviders(f.t, r, f.s, "codex")
	r.Execution().RegisterHarness(execution.NewMockHarness("codex", func(_ context.Context, task execution.TaskExecution, _ execution.ConstraintPackage, dir string) (execution.TaskResult, error) {
		return work(task, dir)
	}))
	f.s.GovernedDrivers = map[string]driver.Driver{"codex": driver.Governed{Provider: "codex", Run: r.marshalProcess05Run(f.s)}}
}

func (f *failedBuildFixture) build(stage string) error { return f.buildTask(stage, failedBuildTask) }

func (f *failedBuildFixture) buildTask(stage, task string) error {
	_, rev, err := f.s.load(f.ctx, failedBuildRun)
	if err != nil {
		return err
	}
	_, err = f.r.ManualRunStage(f.ctx, f.s, failedBuildRun, rev, stage, task)
	return err
}

// approve answers the pending execution approval and returns its ID.
func (f *failedBuildFixture) approve() string { f.t.Helper(); return f.approveTask(failedBuildTask) }

func (f *failedBuildFixture) approveTask(task string) string {
	f.t.Helper()
	runs, err := f.r.Execution().ListRuns(f.ctx)
	if err != nil || len(runs) != 1 {
		f.t.Fatalf("Process 05 runs = %d, %v", len(runs), err)
	}
	id := runs[0].Tasks[task].ApprovalID
	if runs[0].State != execution.RunNeedsApproval || id == "" {
		f.t.Fatalf("no execution approval is waiting: run %s, task %s", runs[0].State, runs[0].Tasks[task].State)
	}
	if err := f.r.Execution().Approve(f.ctx, id, "owner", "approve this build attempt"); err != nil {
		f.t.Fatal(err)
	}
	if _, err := f.s.Resume(f.ctx, failedBuildRun); err != nil {
		f.t.Fatal(err)
	}
	return id
}

func (f *failedBuildFixture) state() marshal.TaskState {
	f.t.Helper()
	run, err := f.s.Snapshot(f.ctx, failedBuildRun)
	if err != nil {
		f.t.Fatal(err)
	}
	return run.Tasks[0].State
}

// A worker that ended without a usable result must leave a task the owner can
// build again: never one that says "dispatched" with nothing running.
func TestFailedGovernedManualBuildCanBeBuiltAgain(t *testing.T) {
	for _, tc := range []struct {
		name  string
		stage string
		fail  func(dir string) (execution.TaskResult, error)
	}{
		{"output pipes held open", "build", func(string) (execution.TaskResult, error) {
			return execution.TaskResult{}, errPipesHeldOpen
		}},
		{"rebuild from scratch", "build.from-scratch", func(string) (execution.TaskResult, error) {
			return execution.TaskResult{}, errPipesHeldOpen
		}},
		{"worker reports no success", "build", func(string) (execution.TaskResult, error) {
			return execution.TaskResult{ErrorMessage: "the worker gave up"}, nil
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var launched []string
			f := newFailedBuildFixture(t, func(task execution.TaskExecution, dir string) (execution.TaskResult, error) {
				launched = append(launched, dir)
				if err := os.WriteFile(filepath.Join(dir, "README.md"), []byte("partial"), 0o600); err != nil {
					return execution.TaskResult{}, err
				}
				return tc.fail(dir)
			})
			if err := f.build("build"); err == nil {
				t.Fatal("the first Build did not ask for approval")
			}
			first := f.approve()
			if err := f.build("build"); err == nil || len(launched) != 1 {
				t.Fatalf("approved Build = %v after %d launches, want its failure", err, len(launched))
			}
			if got := f.state(); got != marshal.Queued {
				t.Fatalf("task is %s after its worker failed, want %s", got, marshal.Queued)
			}
			// The new attempt never inherits the approval of the failed one.
			if err := f.build(tc.stage); err == nil || len(launched) != 1 {
				t.Fatalf("Build again = %v after %d launches, want a new approval request", err, len(launched))
			}
			if second := f.approve(); second == first {
				t.Fatal("the failed attempt's approval was used again")
			}
			_ = f.build(tc.stage)
			if len(launched) != 2 {
				t.Fatalf("launches = %d, want the approved second attempt", len(launched))
			}
			if launched[0] == launched[1] {
				t.Fatal("the second attempt reused the failed checkout")
			}
			if data, err := os.ReadFile(filepath.Join(launched[0], "README.md")); err != nil || string(data) != "partial" {
				t.Fatalf("failed checkout = %q, %v; want it kept", data, err)
			}
		})
	}
}

// Versions before this one left the task dispatched. Opening the project and
// ordering a build each find such a task and free it.
func TestTaskLeftDispatchedByAnEarlierVersionIsFreed(t *testing.T) {
	for _, reopen := range []bool{false, true} {
		name := "at the next build"
		if reopen {
			name = "when the project opens"
		}
		t.Run(name, func(t *testing.T) {
			launches := 0
			work := func(execution.TaskExecution, string) (execution.TaskResult, error) {
				launches++
				return execution.TaskResult{}, errPipesHeldOpen
			}
			f := newFailedBuildFixture(t, work)
			if err := f.build("build"); err == nil {
				t.Fatal("the first Build did not ask for approval")
			}
			f.approve()
			// The attempt as the earlier version recorded it: the worker is
			// collected and the attempt closed, and nothing settles the task.
			ctx, attempt, finish, err := f.r.startManualAttempt(f.ctx, failedBuildRun, failedBuildTask, "build", time.Now().Add(time.Hour))
			if err != nil {
				t.Fatal(err)
			}
			d, err := f.s.dispatchWithBrief(ctx, failedBuildRun, failedBuildTask, "", MarshalTaskBrief, "")
			if err != nil {
				t.Fatal(err)
			}
			if _, err := f.s.CollectHandIn(ctx, failedBuildRun, d); err == nil {
				t.Fatal("the failed worker was accepted")
			}
			_ = finish()
			if err := f.r.Store().FinishManualAttempt(f.ctx, f.r.ProjectID(), attempt.RequestID, "failed", time.Now()); err != nil {
				t.Fatal(err)
			}
			if f.state() != marshal.Dispatched || launches != 1 {
				t.Fatalf("fixture task is %s after %d launches", f.state(), launches)
			}
			if reopen {
				f.open(work)
				if got := f.state(); got != marshal.Queued {
					t.Fatalf("task is %s after reopening, want %s", got, marshal.Queued)
				}
			}
			if err := f.build("build"); err == nil {
				t.Fatal("Build did not ask for a new approval")
			}
			f.approve()
			_ = f.build("build")
			if launches != 2 {
				t.Fatalf("launches = %d, want the approved second attempt", launches)
			}
		})
	}
}

// A build that waits for the owner's execution approval has not failed.
func TestWaitingExecutionApprovalIsNotAFailedBuild(t *testing.T) {
	f := newFailedBuildFixture(t, func(execution.TaskExecution, string) (execution.TaskResult, error) {
		return execution.TaskResult{}, errPipesHeldOpen
	})
	if err := f.build("build"); err == nil || !strings.Contains(err.Error(), "approval") {
		t.Fatalf("Build = %v, want an approval request", err)
	}
	if got := f.state(); got != marshal.Dispatched {
		t.Fatalf("task waiting for approval is %s", got)
	}
	f.approve()
}

// The other task builds on its own; the case below differs only by the failure
// before it.
func TestSecondGovernedManualTaskAsksForItsApproval(t *testing.T) {
	launched := 0
	f := newFailedBuildFixture(t, func(execution.TaskExecution, string) (execution.TaskResult, error) {
		launched++
		return execution.TaskResult{}, errPipesHeldOpen
	}, plan.Task{ID: "note", Title: "add a note", Mutating: true, Weight: 1, Paths: []string{"note.txt"}, Criteria: []string{"the note exists"}})
	if err := f.buildTask("build", "note"); err == nil || !strings.Contains(err.Error(), "approval") || launched != 0 {
		t.Fatalf("Build = %v after %d launches, want its approval request", err, launched)
	}
	f.approveTask("note")
}

// Only an attempt that is known to be over is made available again.
func TestEndedAttemptSelection(t *testing.T) {
	task := func(state execution.TaskExecutionState) execution.TaskExecution {
		return execution.TaskExecution{State: state}
	}
	native := task(execution.TaskFailed)
	native.NativeTurn = &execution.NativeTurnBinding{}
	for _, tc := range []struct {
		name     string
		how      endedAttempt
		task     execution.TaskExecution
		selected bool
		want     bool
	}{
		{"failed sibling", endedAttemptUnknown, task(execution.TaskFailed), false, true},
		{"failed task ordered again", endedAttemptUnknown, task(execution.TaskFailed), true, true},
		{"running in the background", endedAttemptUnknown, task(execution.TaskRunning), true, false},
		{"running during a rebuild order", endedAttemptRebuild, task(execution.TaskRunning), true, false},
		{"running, but its attempt is closed", endedAttemptSettled, task(execution.TaskRunning), true, true},
		{"running sibling", endedAttemptSettled, task(execution.TaskRunning), false, false},
		{"completed result to collect", endedAttemptUnknown, task(execution.TaskCompletedPendingVerify), true, false},
		{"completed result to rebuild", endedAttemptRebuild, task(execution.TaskCompletedPendingVerify), true, true},
		{"completed sibling", endedAttemptRebuild, task(execution.TaskCompletedPendingVerify), false, false},
		{"native turn", endedAttemptSettled, native, true, false},
		{"waiting for approval", endedAttemptSettled, task(execution.TaskNeedsApproval), true, false},
	} {
		if got := tc.how.ended(tc.task, tc.selected); got != tc.want {
			t.Errorf("%s: ended = %v, want %v", tc.name, got, tc.want)
		}
	}
}

// One failed worker does not end the other tasks of the plan.
func TestFailedGovernedManualBuildLeavesTheOtherTaskBuildable(t *testing.T) {
	launched := map[string]int{}
	f := newFailedBuildFixture(t, func(task execution.TaskExecution, _ string) (execution.TaskResult, error) {
		launched[task.TaskID]++
		return execution.TaskResult{}, errPipesHeldOpen
	}, plan.Task{ID: "note", Title: "add a note", Mutating: true, Weight: 1, Paths: []string{"note.txt"}, Criteria: []string{"the note exists"}})
	if err := f.build("build"); err == nil {
		t.Fatal("the first Build did not ask for approval")
	}
	f.approve()
	_ = f.build("build")
	if launched[failedBuildTask] != 1 {
		t.Fatalf("launches = %v", launched)
	}
	if err := f.buildTask("build", "note"); err == nil || !strings.Contains(err.Error(), "approval") || launched["note"] != 0 {
		t.Fatalf("Build of the other task = %v after %v, want its approval request", err, launched)
	}
	f.approveTask("note")
	_ = f.buildTask("build", "note")
	if launched["note"] != 1 {
		t.Fatalf("launches = %v, want the other task's worker to start", launched)
	}
}

// A hand-in the owner sent back is built again under a new approval.
func TestReturnedGovernedHandInCanBeBuiltAgain(t *testing.T) {
	launches := 0
	var f *failedBuildFixture
	f = newFailedBuildFixture(t, func(_ execution.TaskExecution, dir string) (execution.TaskResult, error) {
		launches++
		if _, err := f.r.armHoneypot(dir); err != nil {
			return execution.TaskResult{}, err
		}
		return execution.TaskResult{Success: true}, os.WriteFile(filepath.Join(dir, "README.md"), []byte("fixed\n"), 0o600)
	})
	if err := f.build("build"); err == nil {
		t.Fatal("the first Build did not ask for approval")
	}
	first := f.approve()
	if err := f.build("build"); err != nil || f.state() != marshal.HandedIn {
		t.Fatalf("Build = %v, task %s", err, f.state())
	}
	f.s.ApprovalActor = func(context.Context, string, string) (string, error) { return "owner", nil }
	if _, err := f.s.ReturnByUser(f.ctx, failedBuildRun, failedBuildTask, "say it more clearly"); err != nil {
		t.Fatal(err)
	}
	if err := f.build("build"); err == nil || launches != 1 {
		t.Fatalf("Build again = %v after %d launches, want a new approval request", err, launches)
	}
	if second := f.approve(); second == first {
		t.Fatal("the earlier approval was used again")
	}
	if err := f.build("build"); err != nil || launches != 2 || f.state() != marshal.HandedIn {
		t.Fatalf("rebuild = %v after %d launches, task %s", err, launches, f.state())
	}
}

// Dropping goes through an amended plan here, and a failed build no longer
// stands in its way.
func TestFailedGovernedManualBuildCanBeAmendedAway(t *testing.T) {
	f := newFailedBuildFixture(t, func(execution.TaskExecution, string) (execution.TaskResult, error) {
		return execution.TaskResult{}, errPipesHeldOpen
	}, plan.Task{ID: "note", Title: "add a note", Mutating: true, Weight: 1, Paths: []string{"note.txt"}, Criteria: []string{"the note exists"}})
	if err := f.build("build"); err == nil {
		t.Fatal("the first Build did not ask for approval")
	}
	f.approve()
	_ = f.build("build")
	run, _, err := f.s.load(f.ctx, failedBuildRun)
	if err != nil {
		t.Fatal(err)
	}
	p, err := f.s.Store.GetPlan(f.ctx, run.PlanID, run.PlanVersion)
	if err != nil {
		t.Fatal(err)
	}
	var keep MarshalDraft
	keep.Plan = p
	keep.Plan.Tasks, keep.Plan.Checks = nil, map[string][]string{"note": p.Checks["note"]}
	for _, task := range p.Tasks {
		if task.ID == "note" {
			keep.Plan.Tasks = append(keep.Plan.Tasks, task)
		}
	}
	for _, task := range run.Tasks {
		if task.PlanTaskID == "note" {
			keep.Tasks = append(keep.Tasks, task)
		}
	}
	graph, err := plan.BuildGraph(keep.Plan.Tasks)
	if err != nil {
		t.Fatal(err)
	}
	keep.Plan.Graph, keep.Plan.State = graph, plan.StateReady
	amended, err := f.s.ApplyAmendDraft(f.ctx, failedBuildRun, "remove "+failedBuildTask, keep)
	if err != nil {
		t.Fatal(err)
	}
	if i := taskIndex(amended, failedBuildTask); i >= 0 && amended.Tasks[i].State != marshal.Cancelled {
		t.Fatalf("the removed task is still %s", amended.Tasks[i].State)
	}
}

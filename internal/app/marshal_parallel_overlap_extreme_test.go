//go:build !governed

package app

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/Zen1th53/marshal/internal/execution"
	"github.com/Zen1th53/marshal/internal/goalintake"
	"github.com/Zen1th53/marshal/internal/marshal"
	"github.com/Zen1th53/marshal/internal/marshal/driver"
	"github.com/Zen1th53/marshal/internal/model"
	"github.com/Zen1th53/marshal/internal/plan"
	"github.com/Zen1th53/marshal/internal/projectid"
)

// overlapLaneFixture approves an ULTRA plan of two independent tasks, mul
// and div, as real Process05 task lanes (canonical engine, mock provider
// transport). Both append their own line to the same file, as two functions
// added to one module. write is the worker: it runs in the lane's worktree.
func overlapLaneFixture(t *testing.T, paths map[string]string, checks map[string]string, write func(taskID, worktree string) error) (context.Context, *MarshalService, *ExecutionService) {
	t.Helper()
	ctx := context.Background()
	fixture, _ := marshalUserCloseFixture(t, 1)
	runtime := requiredProcess05TestRuntime(t, fixture)
	ctx = requiredTestOwnerContext(t, runtime, ctx)
	worker := requiredProcess05TestHarnessName("test-harness")
	projectRecord, err := runtime.Store().Project(ctx)
	if err != nil {
		t.Fatal(err)
	}
	goal := planGoal()
	goal.ID, goal.SessionID, goal.ProjectID = "GOAL-overlap", "SESSION-overlap", requiredProcess05TestProjectID(runtime, projectRecord.ID)
	goal.SuccessCriteria = []string{"mul is added", "div is added"}
	if err = runtime.Store().SaveGoalContract(ctx, goal, 0); err != nil {
		t.Fatal(err)
	}
	request := planCreateRequest()
	// A low-risk plan, like the trial's: its lanes need no person's approval.
	request.Assessment = goalintake.Assessment{
		Complexity: goalintake.LevelLow, Ambiguity: goalintake.LevelLow, BlastRadius: goalintake.LevelLow,
		Privilege: goalintake.LevelLow, Reversibility: goalintake.LevelLow, ExternalEffects: goalintake.LevelLow,
		DataSensitivity: goalintake.LevelLow, DependencyDepth: goalintake.LevelLow,
		VerificationDifficulty: goalintake.LevelLow, OperationalCriticality: goalintake.LevelLow,
	}
	request.Tasks = nil
	for _, id := range []string{"mul", "div"} {
		request.Tasks = append(request.Tasks, plan.Task{ID: id, Title: "add " + id, Mutating: true, Weight: 1, Paths: []string{paths[id]}, Criteria: []string{id + " is added"}})
	}
	request = requiredProcess05PlanRequest(request)
	request.SessionID, request.ProjectID = goal.SessionID, projectid.ID(requiredProcess05TestProjectID(runtime, projectRecord.ID))
	p, err := runtime.Plans().Create(ctx, request)
	if err != nil {
		t.Fatal(err)
	}
	p.Mode = plan.ModeUltra
	p.Checks = map[string][]string{"mul": {checks["mul"]}, "div": {checks["div"]}}
	if err = runtime.Store().SavePlan(ctx, p, p.Version); err != nil {
		t.Fatal(err)
	}
	if _, err = runtime.Plans().Approve(ctx, projectid.ID(requiredProcess05TestProjectID(runtime, projectRecord.ID))); err != nil {
		t.Fatal(err)
	}
	requiredRegisterProcess05TestHarness(t, runtime, worker, func(_ context.Context, task execution.TaskExecution, _ execution.ConstraintPackage, worktree string) (execution.TaskResult, error) {
		trap, err := runtime.armHoneypot(worktree)
		if err != nil {
			return execution.TaskResult{}, err
		}
		t.Cleanup(func() { _ = trap.Close() })
		if err := write(task.TaskID, worktree); err != nil {
			return execution.TaskResult{}, err
		}
		return execution.TaskResult{TaskID: task.TaskID, Success: true}, nil
	})
	s, err := runtime.MarshalWired(MarshalWiring{Provider: "codex", Approver: func(context.Context, string, string) (string, error) { return "operator-fixture", nil }})
	if err != nil {
		t.Fatal(err)
	}
	s.GovernedCheck = fixtureCheckRunner
	s.Model = marshalFakeModel{review: marshal.Review{Verdict: marshal.VerdictAccept, Reviewer: "fixture", ArchitectureVerdict: "conforms"}}
	s.InstalledVersion = func(context.Context, string) string { return "1.0" }
	s.CrossReview = func(_ context.Context, _ marshal.Task, h marshal.HandIn, _ marshal.Control) (marshal.Review, string, error) {
		return marshal.Review{ArchitectureVerdict: "conforms", Verdict: marshal.VerdictAccept, Reviewer: "cross-review:other", FreshSession: true, SessionID: "independent-review", EvidenceRefs: []string{"result:" + h.ResultCommit}}, "other", nil
	}
	if err = s.Store.SaveHarnessProfile(ctx, model.HarnessProfile{Harness: worker, InstalledVersion: "1.0", ProbeEvidenceID: "fixture-probe", ProbedAt: time.Now().UTC()}); err != nil {
		t.Fatal(err)
	}
	s.GovernedDrivers[worker] = driver.Governed{Provider: worker, Run: runtime.marshalProcess05Run(s)}
	bound, err := s.BindApprovedPlan(ctx, "overlap-run")
	if err != nil {
		t.Fatal(err)
	}
	if !bound.Process05Bound || !bound.Process05Parallel {
		t.Fatalf("not a parallel lane run: %+v", bound)
	}
	return ctx, s, runtime.Execution()
}

// driveOverlapRun runs the plan to its end the way Auto does, approving each
// task lane the engine asks the person to approve (the fixture's goal
// requires it), and returns the run once nothing more moves.
func driveOverlapRun(ctx context.Context, t *testing.T, s *MarshalService, service *ExecutionService) marshal.Run {
	t.Helper()
	brief := func(marshal.Task, BriefContext) string { return "add your function" }
	var run marshal.Run
	var err error
	for round := 0; round < 12; round++ {
		run, err = s.Execute(ctx, "overlap-run", brief, nil)
		if err != nil {
			t.Fatalf("round %d: %v", round, err)
		}
		merged := 0
		for _, task := range run.Tasks {
			if task.State == marshal.Merged {
				merged++
			}
		}
		if merged == len(run.Tasks) {
			return run
		}
		approved := false
		runs, err := service.ListRuns(ctx)
		if err != nil {
			t.Fatal(err)
		}
		for _, lane := range runs {
			for _, task := range lane.Tasks {
				if task.State == execution.TaskNeedsApproval && task.ApprovalID != "" {
					if err := service.Approve(ctx, task.ApprovalID, "operator-fixture", "approve exact fixture task"); err == nil {
						approved = true
					}
				}
			}
		}
		if run.State == marshal.AwaitingUser {
			if !approved && (run.Pause == nil || run.Pause.Code != marshal.CodeApprovalWait) {
				return run
			}
			if _, err := s.Resume(ctx, "overlap-run"); err != nil {
				t.Fatalf("resume after round %d: %v (%+v)", round, err, run.Pause)
			}
		}
	}
	return run
}

// Two independent tasks of a parallel plan edit the same file (production
// v0.7.2 trial: multiply and divide in calc/ops.py). Both must be delivered
// without the owner: the second never stalls on "its workspace didn't match
// the approved plan", and the delivered file holds both changes.
func TestExtremeParallelTasksEditingOneFileBothMerge(t *testing.T) {
	var mu sync.Mutex
	built := map[string][]string{}
	write := func(id, worktree string) error {
		file := filepath.Join(worktree, "ops.txt")
		data, err := os.ReadFile(file)
		if err != nil && !os.IsNotExist(err) {
			return err
		}
		mu.Lock()
		built[id] = append(built[id], string(data))
		mu.Unlock()
		return os.WriteFile(file, append(data, []byte(id+"\n")...), 0600)
	}
	ctx, s, service := overlapLaneFixture(t,
		map[string]string{"mul": "ops.txt", "div": "ops.txt"},
		map[string]string{"mul": "grep -q mul ops.txt", "div": "grep -q div ops.txt"}, write)
	run := driveOverlapRun(ctx, t, s, service)
	for _, task := range run.Tasks {
		if task.State != marshal.Merged {
			t.Fatalf("%s ended %s (escalation %q, pause %+v); builds %q", task.PlanTaskID, task.State, task.EscalationReason, run.Pause, built)
		}
		if strings.Contains(task.EscalationReason, "lane binding differs") {
			t.Fatalf("%s was refused a lane: %s", task.PlanTaskID, task.EscalationReason)
		}
	}
	// The second task waits for the first to merge and is built once, on it.
	mu.Lock()
	divBuilds := append([]string(nil), built["div"]...)
	mu.Unlock()
	if len(divBuilds) != 1 || !strings.Contains(divBuilds[0], "mul") {
		t.Fatalf("div was not built once on the merged mul: %q", divBuilds)
	}
	head, exists, err := s.observeIntegrationHead(ctx, "overlap-run", run)
	if err != nil || !exists {
		t.Fatalf("no integration head: %v", err)
	}
	content, err := gitMarshal(ctx, s.Repository, "show", head+":ops.txt")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(content, "mul") || !strings.Contains(content, "div") {
		t.Fatalf("delivered file lost a change: %q", content)
	}
}

// A task built in parallel from the old base whose hand-in no longer holds
// on the merged sibling (its approved check fails on the integration head)
// is returned once with that reason and rebuilt on the integration head in
// its next lane: the retry is not refused again, and it merges.
func TestExtremeStaleParallelHandInReworksOnIntegrationHead(t *testing.T) {
	var mu sync.Mutex
	builds := map[string][]bool{}
	write := func(id, worktree string) error {
		_, err := os.Stat(filepath.Join(worktree, "mul.txt"))
		onMul := err == nil
		mu.Lock()
		builds[id] = append(builds[id], onMul)
		mu.Unlock()
		text := id + "\n"
		if id == "div" && onMul {
			text += "after mul\n"
		}
		return os.WriteFile(filepath.Join(worktree, id+".txt"), []byte(text), 0600)
	}
	// div's check holds on its own tree, but not on one that holds mul's
	// change unless div was built on it.
	ctx, s, service := overlapLaneFixture(t,
		map[string]string{"mul": "mul.txt", "div": "div.txt"},
		map[string]string{"mul": "test -f mul.txt", "div": "test -f div.txt && { test ! -f mul.txt || grep -q 'after mul' div.txt; }"}, write)
	run := driveOverlapRun(ctx, t, s, service)
	mu.Lock()
	defer mu.Unlock()
	for _, task := range run.Tasks {
		if task.State != marshal.Merged {
			t.Fatalf("%s ended %s (escalation %q, pause %+v); builds %v", task.PlanTaskID, task.State, task.EscalationReason, run.Pause, builds)
		}
	}
	if got := builds["div"]; len(got) != 2 || got[0] || !got[1] {
		t.Fatalf("div was not built once on the old base and once on the merged head: %v", got)
	}
}

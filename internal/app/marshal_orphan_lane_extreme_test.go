//go:build !governed

package app

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/Zen1th53/marshal/internal/events"
	"github.com/Zen1th53/marshal/internal/execution"
	"github.com/Zen1th53/marshal/internal/marshal"
	"github.com/Zen1th53/marshal/internal/marshal/driver"
	"github.com/Zen1th53/marshal/internal/plan"
	"github.com/Zen1th53/marshal/internal/projectid"
	"github.com/Zen1th53/marshal/internal/statepath"
	"github.com/Zen1th53/marshal/internal/verification"
)

// Marshal was stopped (SIGTERM) while a governed worker ran task convert's
// first lane attempt: after the restart the durable lane is RUNNING and no
// executor of the new runtime owns it. The Marshal's dispatch of convert is
// refused as an orphan; Marshal closes the interrupted attempt (its record
// kept, nothing claimed), tells the person so in plain words, and starts the
// task again in its next lane. The run completes with no pause and no rework
// counted.
func TestExtremeInterruptedLaneClosedAfterRestartAndTaskRunsAgain(t *testing.T) {
	runInterruptedLane(t, false, true, "")
}

// The stop came after the lane was opened and before its worker started.
func TestLaneCutOffBeforeItsWorkerUsesUpNoRetry(t *testing.T) {
	runInterruptedLane(t, false, false, "")
}

func TestInterruptedRunFinalFixBindsFirstModelAndDelivers(t *testing.T) {
	runInterruptedLane(t, true, true, "")
}

// The owner set a worker model in Settings and the approved plan names another
// one: the task is moved to the owner's model and is not stopped by it.
func TestOwnersModelInSettingsReplacesThePlansModel(t *testing.T) {
	runInterruptedLane(t, true, true, "gpt-6.2-sol")
}

func runInterruptedLane(t *testing.T, finalFix, working bool, ownerModel string) {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), 45*time.Second)
	defer cancel()

	fixture, _ := marshalFixture(t, 1)
	runtime := requiredProcess05TestRuntime(t, fixture)
	if err := os.WriteFile(filepath.Join(fixture.Repository, ".git", "info", "exclude"), []byte("/"+statepath.DirName+"/\n/CAPABILITIES.yaml\n/PACK-VERSION.yaml\n/RUNTIME-VERSION.yaml\n"), 0600); err != nil {
		t.Fatal(err)
	}
	ctx = requiredTestOwnerContext(t, runtime, ctx)
	projectRecord, err := runtime.Store().Project(ctx)
	if err != nil {
		t.Fatal(err)
	}
	projectID := requiredProcess05TestProjectID(runtime, projectRecord.ID)
	goal := planGoal()
	goal.ID, goal.SessionID, goal.ProjectID = "GOAL-p05-orphan", "SESSION-p05-orphan", projectID
	goal.SuccessCriteria = []string{"convert.txt exists", "tests.txt exists"}
	if err = runtime.Store().SaveGoalContract(ctx, goal, 0); err != nil {
		t.Fatal(err)
	}
	request := requiredProcess05PlanRequest(planCreateRequest())
	if finalFix {
		// The final fix must bind the first model the worker really offers:
		// the plan names a strong model codex does not list (before ce86789f
		// the fixture plan named "gpt-test"), so each lane, the fix included,
		// is rebound with a recorded switch receipt.
		const unlisted = "gpt-6.2-nova"
		request.Candidates[0].Model = unlisted
		request.HarnessCandidates[0].Profile.DefaultModel = unlisted
		request.HarnessCandidates[0].Profile.SupportedModels = []string{unlisted}
	}
	request.Mode = plan.ModeUltra
	request.SessionID, request.ProjectID = goal.SessionID, projectid.ID(projectID)
	request.Tasks = []plan.Task{
		{ID: "convert", Title: "convert the notes", Mutating: true, Weight: 1, Paths: []string{"convert.txt"}, Criteria: []string{"convert.txt exists"}, Instructions: "Write convert.txt"},
		{ID: "tests", Title: "add the tests", Mutating: true, Weight: 1, Paths: []string{"tests.txt"}, Criteria: []string{"tests.txt exists"}, Instructions: "Write tests.txt"},
	}
	p, err := runtime.Plans().Create(ctx, request)
	if err != nil {
		t.Fatal(err)
	}
	p.Checks = map[string][]string{"convert": {"test -f convert.txt"}, "tests": {"test -f tests.txt"}}
	if err = runtime.Store().SavePlan(ctx, p, p.Version); err != nil {
		t.Fatal(err)
	}
	if _, err = runtime.Plans().Approve(ctx, projectid.ID(projectID)); err != nil {
		t.Fatal(err)
	}
	var turns sync.Map
	requiredRegisterProcess05TestHarness(t, runtime, "codex", func(_ context.Context, task execution.TaskExecution, _ execution.ConstraintPackage, worktree string) (execution.TaskResult, error) {
		count, _ := turns.LoadOrStore(task.TaskID, new(atomic.Int32))
		count.(*atomic.Int32).Add(1)
		trap, err := runtime.armHoneypot(worktree)
		if err != nil {
			return execution.TaskResult{}, err
		}
		t.Cleanup(func() { _ = trap.Close() })
		file, content := task.TaskID+".txt", "done\n"
		if task.TaskID == "final-fix-1" {
			file, content = "convert.txt", "corrected\n"
		}
		if err := os.WriteFile(filepath.Join(worktree, file), []byte(content), 0600); err != nil {
			return execution.TaskResult{}, err
		}
		return execution.TaskResult{TaskID: task.TaskID, Success: true}, nil
	})
	var activity []string
	var activityMu sync.Mutex
	s, err := runtime.MarshalWired(MarshalWiring{Provider: "codex", Approver: func(context.Context, string, string) (string, error) { return "operator", nil }})
	if err != nil {
		t.Fatal(err)
	}
	settings, err := s.Store.GetMarshalSettings(ctx, s.ProjectID)
	if err != nil {
		t.Fatal(err)
	}
	settings.Value.ReviewPolicy.FinalProvider = "claude"
	if ownerModel != "" {
		if err := settings.Value.SetWorkerDefaultModel("codex", ownerModel); err != nil {
			t.Fatal(err)
		}
	}
	if _, err = s.Store.SetMarshalSettings(ctx, s.ProjectID, settings.Value, settings.Revision); err != nil {
		t.Fatal(err)
	}
	s.GateState = fixture.GateState
	s.ModelProvider = "review-test"
	s.Model = marshalFakeModel{review: marshal.Review{ArchitectureVerdict: "conforms", Verdict: marshal.VerdictAccept, Reviewer: "marshal"}}
	s.GovernedCheck = fixtureCheckRunner
	s.InstalledVersion = installedCLIVersion
	s.RecordActivity = func(line string) { activityMu.Lock(); activity = append(activity, line); activityMu.Unlock() }
	// Keep the builder and the independent host verifier on the fixture
	// CLIs, with the same model and sign-in checks as a real restart.
	strongFixtureProviders(t, runtime, s, "codex", "claude")
	s.GovernedDrivers = map[string]driver.Driver{"codex": driver.Governed{Provider: "codex", Run: runtime.marshalProcess05Run(s)}}
	s.CrossReview = func(_ context.Context, task marshal.Task, _ marshal.HandIn, _ marshal.Control) (marshal.Review, string, error) {
		return marshal.Review{ArchitectureVerdict: "conforms", Verdict: marshal.VerdictAccept, Reviewer: "second", EvidenceRefs: []string{"check:" + task.Checks[0].Command}}, "review-test", nil
	}
	if finalFix {
		verify := s.requiredCanonicalVerification
		s.requiredCanonicalVerification = func(ctx context.Context, id string, run marshal.Run, head string) (verification.Session, verification.Binding, error) {
			if run.FinalFixRound == 0 {
				return verification.Session{}, verification.Binding{}, &architectureNotAcceptedError{
					Head: head, Outcome: "INCOMPATIBLE", Shortfalls: []architectureShortfall{{What: "the converted text", Status: "FAIL", Reason: "convert.txt must contain corrected"}},
				}
			}
			return verify(ctx, id, run, head)
		}
	}
	s.Verify = fixture.Verify
	s.VerifierProvider = fixtureVerifierProvider(runtime, "verifier-test")
	if s.process05CloseOrphanLane == nil {
		t.Fatal("the runtime does not close an interrupted lane")
	}
	const id = "p05-orphan"
	if _, err = s.BindApprovedPlan(ctx, id); err != nil {
		t.Fatal(err)
	}
	bound, _, err := s.load(ctx, id)
	if err != nil {
		t.Fatal(err)
	}
	convert := bound.Tasks[taskIndex(bound, "convert")]

	// The earlier process: it opened convert's first lane and its worker
	// started, then Marshal was killed before anything was recorded.
	approved, err := runtime.Store().GetPlan(ctx, bound.PlanID, bound.PlanVersion)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = runtime.Plans().Handoff(ctx, goal.SessionID, s.CanonicalPlanProjectID()); err != nil {
		t.Fatal(err)
	}
	parent, err := runtime.Execution().StartRunBound(ctx, goal.SessionID, s.CanonicalPlanProjectID(), approved.ID, approved.Version, approved.Goal.RequestDigest+"/"+approved.Goal.ConstraintDigest)
	if err != nil {
		t.Fatal(err)
	}
	engine := runtime.Execution().Engine()
	if err = engine.SetTaskLaneParent(ctx, parent.RunID, bound.BaseCommit); err != nil {
		t.Fatal(err)
	}
	lane, err := engine.OpenTaskLane(ctx, parent.RunID, "convert", convert.BaseCommit)
	if err != nil {
		t.Fatal(err)
	}
	disk, err := execution.NewFileRunStore(filepath.Join(runtime.layout.Root, statepath.DirName, "execution", "runs"))
	if err != nil {
		t.Fatal(err)
	}
	interrupted, err := disk.GetRun(ctx, lane.RunID)
	if err != nil {
		t.Fatal(err)
	}
	task := interrupted.Tasks["convert"]
	started := time.Now().UTC()
	if working {
		task.State, task.Attempts, task.StartedAt = execution.TaskRunning, 1, &started
	}
	interrupted.Tasks["convert"] = task
	interrupted.State, interrupted.CurrentPhase = execution.RunRunning, execution.PhaseExecuting
	if err = disk.UpdateRun(ctx, interrupted); err != nil {
		t.Fatal(err)
	}
	// The restart: this runtime's execution layer reopens from the durable
	// store, with no executor for the lane.
	runtime.execMu.Lock()
	runtime.execService = nil
	runtime.execMu.Unlock()
	service := runtime.Execution()
	if reopened, err := service.GetRun(ctx, lane.RunID); err != nil || reopened.State != execution.RunRunning {
		t.Fatalf("the restarted runtime does not see the interrupted lane: %v", err)
	}

	brief := func(marshal.Task, BriefContext) string { return "do the approved task" }
	observe := func(marshal.Run) {
		if card, confirmed := runtime.OwnerDeliveryStatus(id); card.RunID == id && !confirmed {
			if err := runtime.ConfirmOwnerDelivery(ctx, card, "test owner confirms delivery"); err != nil {
				t.Error(err)
				cancel()
			}
		}
	}
	var finished marshal.Run
	for range 20 {
		finished, err = s.Execute(ctx, id, brief, observe)
		if err != nil || finished.State != marshal.AwaitingUser || finished.Pause == nil || finished.Pause.Code != marshal.CodeApprovalWait {
			break
		}
		runs, err := service.ListRuns(ctx)
		if err != nil {
			t.Fatal(err)
		}
		for _, run := range runs {
			if task := run.Tasks[run.LaneTaskID]; run.ParentRunID != "" && task.State == execution.TaskNeedsApproval {
				if err = service.Approve(ctx, task.ApprovalID, "operator", "approve the exact task"); err != nil {
					t.Fatal(err)
				}
			}
		}
		if _, err = s.Resume(ctx, id); err != nil {
			t.Fatal(err)
		}
	}
	if err != nil {
		t.Fatalf("the run failed after the restart: %v (pause %+v)", err, finished.Pause)
	}
	if finished.State != marshal.Closed || finished.Pause != nil {
		t.Fatalf("the run did not pass verification: %s %+v", finished.State, finished.Pause)
	}
	for _, task := range finished.Tasks {
		if task.State != marshal.Merged || len(task.ReturnsByAgent) != 0 {
			t.Fatalf("task %s ended %s (returns %v)", task.PlanTaskID, task.State, task.ReturnsByAgent)
		}
		// Only an attempt that was at work uses up an automatic retry.
		if want := map[bool]int{true: 1}[working]; task.PlanTaskID == "convert" && task.AutomaticFreshRetries != want {
			t.Fatalf("the restart used up %d automatic retries, want %d", task.AutomaticFreshRetries, want)
		}
	}
	if finalFix {
		parts, err := runtime.process05Runs(ctx, finished)
		if err != nil || finished.FinalFixTask != "final-fix-1" || len(parts) != 2 || len(parts[0].RetainedMerges) != 2 ||
			parts[0].TaskProviderSwitches[finished.FinalFixTask].Receipt == "" || parts[1].LaneTaskID != finished.FinalFixTask {
			detail := ""
			if len(parts) > 0 {
				detail = fmt.Sprintf("; root retained merges %v, switches %+v", parts[0].RetainedMerges, parts[0].TaskProviderSwitches)
			}
			if len(parts) > 1 {
				detail += fmt.Sprintf("; second run lane task %q", parts[1].LaneTaskID)
			}
			t.Fatalf("expected one rebound fix lane with both merges retained, got %d runs, fix %q: %v%s", len(parts), finished.FinalFixTask, err, detail)
		}
	}
	closed, err := service.GetRun(ctx, lane.RunID)
	if err != nil {
		t.Fatal(err)
	}
	if closed.State != execution.RunPaused || closed.Tasks["convert"].ResultCommit != "" || (closed.Tasks["convert"].StartedAt != nil) != working {
		t.Fatalf("the interrupted attempt was not closed with its record: %s %+v", closed.State, closed.Tasks["convert"])
	}
	root, err := service.GetRun(ctx, parent.RunID)
	if err != nil {
		t.Fatal(err)
	}
	if next := root.TaskLanes["convert"]; next != execution.TaskLaneID(parent.RunID, "convert", 1) {
		t.Fatalf("convert did not run in its next lane: %s", next)
	}
	if count, _ := turns.Load("convert"); count == nil || count.(*atomic.Int32).Load() != 1 {
		t.Fatalf("convert ran %v turns after the restart, want one", count)
	}
	want := "convert the notes: its earlier attempt was interrupted; Marshal closed it and will start the task again."
	activityMu.Lock()
	said := strings.Join(activity, "\n")
	activityMu.Unlock()
	if !strings.Contains(said, want) || strings.Contains(said, "didn't match") {
		t.Fatalf("activity does not say the attempt was interrupted:\n%s", said)
	}
	decisions, err := s.Store.MarshalDecisions(ctx, id)
	if err != nil {
		t.Fatal(err)
	}
	recorded := false
	for _, ev := range decisions {
		if ev.Type == events.EventTypeMarshalTaskReturned && ev.Data["summary"] == want && strings.Contains(fmt.Sprint(ev.Data["reason"]), "orphan task lane requires explicit reconciliation") {
			recorded = true
		}
	}
	if !recorded {
		t.Fatal("the closed attempt's event lost the plain summary or the raw refusal")
	}
}

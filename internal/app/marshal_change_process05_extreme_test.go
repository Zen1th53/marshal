//go:build !governed

package app

import (
	"context"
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
	"github.com/Zen1th53/marshal/internal/statepath"
)

// An ordinary Auto run from its approved plan to Deliver, the owner's change
// at the card (the goal keeps its ID and gets a later revision), one approval,
// and one delivery with both results.
func TestChangeAtTheDeliverCardIsBuiltAndDeliveredByTheSameRun(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 60*time.Second)
	defer cancel()
	fixture, _ := marshalFixture(t, 1)
	runtime := requiredProcess05TestRuntime(t, fixture)
	if err := os.WriteFile(filepath.Join(fixture.Repository, ".git", "info", "exclude"), []byte("/"+statepath.DirName+"/\n/CAPABILITIES.yaml\n/PACK-VERSION.yaml\n/RUNTIME-VERSION.yaml\n"), 0600); err != nil {
		t.Fatal(err)
	}
	ctx = requiredTestOwnerContext(t, runtime, ctx)
	project, err := runtime.Store().Project(ctx)
	if err != nil {
		t.Fatal(err)
	}
	projectID := requiredProcess05TestProjectID(runtime, project.ID)
	goal := planGoal()
	goal.ID, goal.SessionID, goal.ProjectID = "GOAL-p05-change", "SESSION-p05-change", projectID
	goal.SuccessCriteria = []string{"first.txt exists"}
	if err = runtime.Store().SaveGoalContract(ctx, goal, 0); err != nil {
		t.Fatal(err)
	}
	request := requiredProcess05PlanRequest(planCreateRequest())
	request.Mode = plan.ModeUltra
	request.SessionID, request.ProjectID = goal.SessionID, projectid.ID(projectID)
	first := plan.Task{ID: "first", Title: "write the first file", Mutating: true, Weight: 1, Paths: []string{"first.txt"}, Criteria: []string{"first.txt exists"}, Instructions: "Write first.txt"}
	second := plan.Task{ID: "second", Title: "write the second file", Mutating: true, Weight: 1, Paths: []string{"second.txt"}, Criteria: []string{"second.txt exists"}, Instructions: "Write second.txt", DependsOn: []string{"first"}}
	request.Tasks = []plan.Task{first}
	p, err := runtime.Plans().Create(ctx, request)
	if err != nil {
		t.Fatal(err)
	}
	p.Checks = map[string][]string{"first": {"test -f first.txt"}}
	if err = runtime.Store().SavePlan(ctx, p, p.Version); err != nil {
		t.Fatal(err)
	}
	if _, err = runtime.Plans().Approve(ctx, projectid.ID(projectID)); err != nil {
		t.Fatal(err)
	}
	requiredRegisterProcess05TestHarness(t, runtime, "codex", func(_ context.Context, task execution.TaskExecution, _ execution.ConstraintPackage, worktree string) (execution.TaskResult, error) {
		trap, err := runtime.armHoneypot(worktree)
		if err != nil {
			return execution.TaskResult{}, err
		}
		t.Cleanup(func() { _ = trap.Close() })
		if task.TaskID == "second" {
			if _, err := os.Stat(filepath.Join(worktree, "first.txt")); err != nil {
				t.Errorf("the change is not built on the merged work: %v", err)
			}
		}
		if err := os.WriteFile(filepath.Join(worktree, task.TaskID+".txt"), []byte("done\n"), 0600); err != nil {
			return execution.TaskResult{}, err
		}
		return execution.TaskResult{TaskID: task.TaskID, Success: true}, nil
	})
	s, err := runtime.MarshalWired(MarshalWiring{Provider: "codex", Approver: func(context.Context, string, string) (string, error) { return "operator", nil }})
	if err != nil {
		t.Fatal(err)
	}
	settings, err := s.Store.GetMarshalSettings(ctx, s.ProjectID)
	if err != nil {
		t.Fatal(err)
	}
	settings.Value.ReviewPolicy.FinalProvider = "claude"
	if _, err = s.Store.SetMarshalSettings(ctx, s.ProjectID, settings.Value, settings.Revision); err != nil {
		t.Fatal(err)
	}
	s.GateState = fixture.GateState
	s.ModelProvider = "review-test"
	s.Model = marshalFakeModel{review: marshal.Review{ArchitectureVerdict: "conforms", Verdict: marshal.VerdictAccept, Reviewer: "marshal"}}
	s.GovernedCheck = fixtureCheckRunner
	s.InstalledVersion = installedCLIVersion
	strongFixtureProviders(t, runtime, s, "codex", "claude")
	s.GovernedDrivers = map[string]driver.Driver{"codex": driver.Governed{Provider: "codex", Run: runtime.marshalProcess05Run(s)}}
	s.CrossReview = func(_ context.Context, task marshal.Task, _ marshal.HandIn, _ marshal.Control) (marshal.Review, string, error) {
		return marshal.Review{ArchitectureVerdict: "conforms", Verdict: marshal.VerdictAccept, Reviewer: "second", EvidenceRefs: []string{"check:" + task.Checks[0].Command}}, "review-test", nil
	}
	s.Verify = fixture.Verify
	s.VerifierProvider = fixtureVerifierProvider(runtime, "verifier-test")

	const id = "p05-change"
	bound, err := s.BindApprovedPlan(ctx, id)
	if err != nil {
		t.Fatal(err)
	}
	// drive runs the approved work, answering each exact task approval.
	drive := func(observe MarshalObserver) (marshal.Run, error) {
		for {
			run, err := s.Execute(ctx, id, func(marshal.Task, BriefContext) string { return "do the approved task" }, observe)
			if err != nil || run.State != marshal.AwaitingUser || run.Pause == nil || run.Pause.Code != marshal.CodeApprovalWait {
				return run, err
			}
			service := runtime.Execution()
			runs, err := service.ListRuns(ctx)
			if err != nil {
				return run, err
			}
			for _, lane := range runs {
				if task := lane.Tasks[lane.LaneTaskID]; lane.ParentRunID != "" && task.State == execution.TaskNeedsApproval {
					if err := service.Approve(ctx, task.ApprovalID, "operator", "approve the exact task"); err != nil {
						return run, err
					}
				}
			}
			if run, err = s.Resume(ctx, id); err != nil {
				return run, err
			}
		}
	}
	type outcome struct {
		run marshal.Run
		err error
	}
	card, ended := make(chan struct{}, 1), make(chan outcome, 1)
	go func() {
		run, err := drive(func(marshal.Run) {
			if request, confirmed := runtime.OwnerDeliveryStatus(id); request.RunID == id && !confirmed {
				select {
				case card <- struct{}{}:
				default:
				}
			}
		})
		ended <- outcome{run, err}
	}()
	select {
	case <-card:
	case got := <-ended:
		t.Fatalf("the run ended before its Deliver card: %s %+v %v", got.run.State, got.run.Pause, got.err)
	}

	goal.DesiredOutcome += ", with a second file"
	goal.SuccessCriteria = []string{"first.txt exists", "second.txt exists"}
	if err = runtime.Store().SaveGoalContract(ctx, goal, 1); err != nil {
		t.Fatal(err)
	}
	request.Tasks = []plan.Task{first, second}
	request.Checks = map[string][]string{"first": {"test -f first.txt"}, "second": {"test -f second.txt"}}
	built, err := runtime.Plans().Build(ctx, request)
	if err != nil {
		t.Fatal(err)
	}
	tasks, err := s.approvedPlanTasks(built, built.Tasks, id, bound.BaseCommit)
	if err != nil {
		t.Fatal(err)
	}
	draft := MarshalDraft{Plan: built, Tasks: tasks}
	if target, err := s.PlanDraftTarget(ctx, id, goal.ID, draft); err != nil || target == DraftNewRun {
		t.Fatalf("the change would leave its run: %v %v", target, err)
	}
	changed, err := s.StartPlanningFromDraft(ctx, id, goal.OriginalRequest, draft, marshal.Budget{})
	if err != nil {
		t.Fatalf("the change was refused at the Deliver card: %v", err)
	}
	if !changed.AmendmentPendingResume || changed.Tasks[0].State != marshal.Merged {
		t.Fatalf("the change did not keep the merged work: %+v", changed)
	}
	if got := <-ended; got.err != nil || got.run.State != marshal.Drafting {
		t.Fatalf("the execution did not hand over to the change: %s %v", got.run.State, got.err)
	}
	if approved, err := s.Approve(ctx, id); err != nil || approved.State != marshal.Approved {
		t.Fatalf("one approval does not continue the run: %s %+v %v", approved.State, approved.Pause, err)
	}
	finished, err := drive(func(marshal.Run) {
		if request, confirmed := runtime.OwnerDeliveryStatus(id); request.RunID == id && !confirmed {
			if err := runtime.ConfirmOwnerDelivery(ctx, request, "test owner confirms delivery"); err != nil {
				t.Error(err)
				cancel()
			}
		}
	})
	if err != nil {
		t.Fatalf("the changed run failed: %v (pause %+v)", err, finished.Pause)
	}
	if finished.State != marshal.Closed || finished.FinalCheckCommit == "" || finished.FinalCheckCommit != marshalGit(t, s.Repository, "rev-parse", "HEAD") {
		t.Fatalf("delivery: %s, final check on %q", finished.State, finished.FinalCheckCommit)
	}
	for _, name := range []string{"first.txt", "second.txt"} {
		if got := marshalGit(t, s.Repository, "show", "HEAD:"+name); strings.TrimSpace(got) != "done" {
			t.Fatalf("%s was not delivered: %q", name, got)
		}
	}
	if latest, _, err := s.Store.LatestMarshalRun(ctx, s.ProjectID); err != nil || latest != id {
		t.Fatalf("the change started another run: %s %v", latest, err)
	}
}

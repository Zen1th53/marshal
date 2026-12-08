//go:build governed

package app

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/Zen1th53/marshal/internal/execution"
	"github.com/Zen1th53/marshal/internal/marshal"
	"github.com/Zen1th53/marshal/internal/marshal/driver"
	"github.com/Zen1th53/marshal/internal/model"
	"github.com/Zen1th53/marshal/internal/projectid"
)

func TestStoppedGovernedManualBuildRequiresFreshApproval(t *testing.T) {
	for _, result := range []string{"cancellation", "late success", "late provider error"} {
		t.Run(result, func(t *testing.T) {
			testStoppedGovernedManualBuild(t, result)
		})
	}
}

func testStoppedGovernedManualBuild(t *testing.T, result string) {
	ctx := t.Context()
	root := runtimeRepo(t).Path()
	if _, err := Bootstrap(ctx, root); err != nil {
		t.Fatal(err)
	}
	r, err := Open(ctx, root)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = r.Close() })
	settings := marshal.DefaultSettings()
	settings.WorkMode = marshal.WorkModeManual
	if _, _, err := r.Store().CommitMarshalSettings(ctx, r.ProjectID(), settings, 0, "owner"); err != nil {
		t.Fatal(err)
	}
	owner, err := r.OpenLocalControl(ctx)
	if err != nil {
		t.Fatal(err)
	}
	ctx = owner.Context(ctx)
	goal := planGoal()
	goal.ProjectID = r.ProjectIdentity()
	if err := r.Store().SaveGoalContract(ctx, goal, 0); err != nil {
		t.Fatal(err)
	}
	req := planCreateRequest()
	req.ProjectID = projectid.ID(goal.ProjectID)
	p, err := r.Plans().Create(ctx, req)
	if err != nil {
		t.Fatal(err)
	}
	p.Checks = map[string][]string{"fix": {"grep -q fixed README.md"}}
	if err := r.Store().SavePlan(ctx, p, p.Version); err != nil {
		t.Fatal(err)
	}
	if _, err := r.Plans().Approve(ctx, req.ProjectID); err != nil {
		t.Fatal(err)
	}
	const worker, runID, task = "test-harness", "run", "fix"
	s := r.Marshal()
	fixture, _ := marshalFixture(t, 1)
	s.GateState, s.GovernedCheck = fixture.GateState, fixtureCheckRunner
	s.ModelProvider = worker
	s.InstalledVersion = func(context.Context, string) string { return "1.0" }
	if err := r.Store().SaveHarnessProfile(ctx, model.HarnessProfile{Harness: worker, InstalledVersion: "1.0", ProbeEvidenceID: "test", ProbedAt: time.Now()}); err != nil {
		t.Fatal(err)
	}
	started := make(chan string, 2)
	r.Execution().RegisterHarness(execution.NewMockHarness(worker, func(ctx context.Context, task execution.TaskExecution, _ execution.ConstraintPackage, dir string) (execution.TaskResult, error) {
		if task.Attempts == 1 {
			if err := os.WriteFile(filepath.Join(dir, "README.md"), []byte("partial"), 0o600); err != nil {
				return execution.TaskResult{}, err
			}
			started <- dir
			<-ctx.Done()
			switch result {
			case "late success":
				return execution.TaskResult{Success: true}, nil
			case "late provider error":
				return execution.TaskResult{}, errors.New("late provider error")
			default:
				return execution.TaskResult{}, ctx.Err()
			}
		}
		started <- dir
		return execution.TaskResult{}, errors.New("end retry after observing launch")
	}))
	s.GovernedDrivers = map[string]driver.Driver{worker: driver.Governed{Provider: worker, Run: r.marshalProcess05Run(s)}}
	if _, err := s.BindApprovedPlan(ctx, runID); err != nil {
		t.Fatal(err)
	}
	build := func(ctx context.Context) error {
		_, rev, err := s.load(ctx, runID)
		if err != nil {
			return err
		}
		_, err = r.ManualRunStage(ctx, s, runID, rev, "build", task)
		return err
	}
	canonical := func() execution.ExecutionRun {
		t.Helper()
		runs, err := r.Execution().ListRuns(ctx)
		if err != nil || len(runs) != 1 {
			t.Fatalf("Process 05 runs = %d, %v", len(runs), err)
		}
		return runs[0]
	}
	approve := func(id string) {
		t.Helper()
		if err := r.Execution().Approve(ctx, id, "owner", "approve this build attempt"); err != nil {
			t.Fatal(err)
		}
	}
	resume := func() {
		t.Helper()
		if _, err := s.Resume(ctx, runID); err != nil {
			t.Fatal(err)
		}
	}
	if err := build(ctx); err == nil {
		t.Fatal("initial Build did not require approval")
	}
	first := canonical().Tasks[task].ApprovalID
	if first == "" {
		t.Fatal("initial Build has no execution approval")
	}
	approve(first)
	resume()

	const stopID = "stop-governed-build"
	buildCtx, cancel := context.WithCancel(ctx)
	defer cancel()
	done := make(chan error, 1)
	go func() { done <- build(WithManualAttemptRequest(buildCtx, stopID)) }()
	var original string
	select {
	case original = <-started:
	case err := <-done:
		t.Fatalf("approved Build did not launch: %v", err)
	case <-time.After(10 * time.Second):
		t.Fatal("approved Build did not launch")
	}
	if stopped, err := r.StopManualAttempt(ctx, runID, stopID); !stopped || err != nil {
		t.Fatalf("Stop = %v, %v", stopped, err)
	}
	if err := <-done; !errors.Is(err, errManualAttemptStopped) {
		t.Fatalf("stopped Build = %v", err)
	}
	stoppedRun, err := s.Snapshot(ctx, runID)
	if err != nil || stoppedRun.Tasks[0].State != marshal.Queued {
		t.Fatalf("stopped Build not queued: %+v, %v", stoppedRun.Tasks, err)
	}
	if err := build(ctx); err == nil {
		t.Fatal("retry did not require approval")
	}
	retry := canonical()
	second := retry.Tasks[task].ApprovalID
	if retry.State != execution.RunNeedsApproval || second == "" || second == first {
		t.Fatalf("retry Process 05 state = %s/%s, approval unchanged = %v", retry.State, retry.Tasks[task].State, second == first)
	}
	select {
	case <-started:
		t.Fatal("retry launched before approval")
	default:
	}
	approve(second)
	resume()
	_ = build(ctx)
	select {
	case dir := <-started:
		if dir == original {
			t.Fatal("retry reused the stopped checkout")
		}
	default:
		t.Fatal("fresh approval did not launch the retry")
	}
	if data, err := os.ReadFile(filepath.Join(original, "README.md")); err != nil || string(data) != "partial" {
		t.Fatalf("stopped checkout = %q, %v", data, err)
	}
}

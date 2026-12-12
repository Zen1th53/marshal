package tui

import (
	"context"
	"testing"
	"time"

	"github.com/Zen1th53/marshal/internal/app"
	"github.com/Zen1th53/marshal/internal/marshal"
	"github.com/Zen1th53/marshal/internal/plan"
)

// A legacy targeted spelling still takes the same Board-wide Stop path.
func TestManualStopStopsEveryStartingBuild(t *testing.T) {
	w, _ := receiptTestWorkspace(t, "manual-parallel-stop")
	enableManualPlanningForTest(t, w)
	ctx := t.Context()
	one, cancelOne := context.WithCancelCause(ctx)
	two, cancelTwo := context.WithCancelCause(ctx)
	defer cancelOne(nil)
	defer cancelTwo(nil)
	w.registerStartingBuild("run", "one", "request-one", cancelOne)
	w.registerStartingBuild("run", "two", "request-two", cancelTwo)
	if _, err := w.ExecuteCommand(ctx, "/marshal stop two"); err != nil {
		t.Fatal(err)
	}
	if !app.IsManualAttemptStopped(context.Cause(one)) || !app.IsManualAttemptStopped(context.Cause(two)) {
		t.Fatalf("Stop did not reach both build admissions: %v, %v", context.Cause(one), context.Cause(two))
	}
	if got := len(w.cmd.stoppedManual); got != 2 {
		t.Fatalf("recorded %d admissions for Continue, want 2", got)
	}
}

// A stop typed while a background build is still starting (its attempt not
// recorded yet) stops that build instead of finding nothing to stop.
func TestManualStopReachesABuildStillStarting(t *testing.T) {
	w, rt := receiptTestWorkspace(t, "manual-starting-stop")
	enableManualPlanningForTest(t, w)
	if _, err := w.ExecuteCommand(t.Context(), "/goal create Build one thing"); err != nil {
		t.Fatal(err)
	}
	goal, err := w.manualGoal(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	const runID = "RUN-starting-stop"
	p := plan.ExecutionPlan{ID: "PLAN-starting-stop", ProjectID: rt.Marshal().CanonicalPlanProjectID(), Version: 1,
		State: plan.StateApproved, Mode: plan.ModeStandard, Goal: plan.BindGoal(goal)}
	if err := w.store.SavePlan(t.Context(), p, 0); err != nil {
		t.Fatal(err)
	}
	run := marshal.Run{PlanID: p.ID, PlanVersion: p.Version, State: marshal.Dispatching, Settings: marshal.DefaultSettings(),
		Tasks: []marshal.Task{{PlanTaskID: "one", State: marshal.Queued}}}
	run.Settings.WorkMode = marshal.WorkModeManual
	seedMarshalRunForReceiptTest(t, w, runID, run)
	entered, ended := make(chan struct{}), make(chan error, 1)
	if _, err := w.startManualBuild(t.Context(), runID, "one", func(bg context.Context) (string, error) {
		close(entered)
		<-bg.Done() // still starting: no attempt is recorded
		err := context.Cause(bg)
		ended <- err
		return "", err
	}, 10*time.Millisecond); err != nil {
		t.Fatal(err)
	}
	<-entered
	if _, err := w.ExecuteCommand(t.Context(), "/stop"); err != nil {
		t.Fatal(err)
	}
	select {
	case err := <-ended:
		if !app.IsManualAttemptStopped(err) {
			t.Fatalf("starting build ended with %v, want stopped by owner", err)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("the starting build was not stopped")
	}
	for deadline := time.Now().Add(10 * time.Second); len(w.startingManualBuilds(nil)) != 0; time.Sleep(10 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatal("the stopped build is still listed as starting")
		}
	}
}

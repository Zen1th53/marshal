package tui

import (
	"context"
	"errors"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/Zen1th53/marshal/internal/app"
	"github.com/Zen1th53/marshal/internal/chattransport"
	"github.com/Zen1th53/marshal/internal/marshal"
	"github.com/Zen1th53/marshal/internal/model"
	"github.com/Zen1th53/marshal/internal/plan"
)

// Two orders were stopped, and the owner works on one of them himself. Continue
// leaves that one stopped, says why, and goes on with the other.
func TestContinueLeavesOutATaskTheOwnerWorksOn(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	standInProvider(t, func(string) (chattransport.Transport, error) { return newFakeChatTransport(), nil })
	w, rt := receiptTestWorkspace(t, "continue-taken-over")
	enableManualPlanningForTest(t, w)
	if _, err := w.ExecuteCommand(t.Context(), "/goal create Build two things"); err != nil {
		t.Fatal(err)
	}
	goal, err := w.manualGoal(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	const runID = "RUN-two-orders"
	p := plan.ExecutionPlan{ID: "PLAN-two-orders", ProjectID: rt.Marshal().CanonicalPlanProjectID(), Version: 1,
		State: plan.StateApproved, Mode: plan.ModeStandard, Goal: plan.BindGoal(goal)}
	if err := w.store.SavePlan(t.Context(), p, 0); err != nil {
		t.Fatal(err)
	}
	run := marshal.Run{PlanID: p.ID, PlanVersion: p.Version, State: marshal.Dispatching, Settings: marshal.DefaultSettings(),
		Tasks: []marshal.Task{{PlanTaskID: "mine", State: marshal.Queued}, {PlanTaskID: "other", State: marshal.Queued}}}
	run.Settings.WorkMode = marshal.WorkModeManual
	seedMarshalRunForReceiptTest(t, w, runID, run)
	var stopped []marshal.ManualAttempt
	for _, task := range []string{"mine", "other"} {
		now := time.Now()
		a := marshal.ManualAttempt{RequestID: "stopped-" + task, RunID: runID, TaskID: task, Stage: "build", Phase: "build", Started: now, Deadline: now.Add(time.Hour)}
		if err := w.store.StartManualAttempt(t.Context(), rt.ProjectID(), a); err != nil {
			t.Fatal(err)
		}
		if err := w.store.FinishManualAttempt(t.Context(), rt.ProjectID(), a.RequestID, "stopped by owner", now); err != nil {
			t.Fatal(err)
		}
		stopped = append(stopped, a)
	}

	host, err := app.NewExecutionHost(rt)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = host.Shutdown(context.Background()) })
	// The host opens its conversations when somebody first asks for them.
	if _, err := host.EarlierConversation(t.Context(), "none"); !errors.Is(err, model.ErrNotFound) {
		t.Fatal(err)
	}
	if _, err := host.Sessions().Launch(t.Context(), app.HostLaunch{Role: app.HostRoleSession, Provider: "claude", Binary: "/provider", RunID: runID, TaskID: "mine"}); err != nil {
		t.Fatal(err)
	}

	h := w.cmd
	h.workControlMu.Lock() // as its caller does; the build that goes on reports after it
	h.stoppedManual = stopped
	before := w.outputSeq.Load()
	_, err = h.continueManualWork(t.Context())
	left := slices.Clone(h.stoppedManual)
	h.workControlMu.Unlock()
	if err == nil || !strings.Contains(err.Error(), "mine: finish or close your conversation with Claude") || strings.Contains(err.Error(), "other") {
		t.Errorf("Continue says %v", err)
	}
	if len(left) != 1 || left[0].TaskID != "mine" {
		t.Errorf("still stopped: %+v", left)
	}
	// The other one was given to the builder, which answers for itself.
	chatWaitFor(t, "the other build to answer", func() bool { return w.outputSeq.Load() != before })
}

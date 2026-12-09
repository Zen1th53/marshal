package tui

import (
	"strings"
	"testing"
	"time"

	"github.com/Zen1th53/marshal/internal/marshal"
	"github.com/Zen1th53/marshal/internal/plan"
)

// With several Manual builds of one run running, a bare /marshal stop and
// Shift+X stop none of them and ask which; /marshal stop <task> picks one.
// Each build has its own lane, and the build line shows its time and limit.
func TestManualStopAsksWhichBuildWhenSeveralRun(t *testing.T) {
	w, rt := receiptTestWorkspace(t, "manual-parallel-stop")
	enableManualPlanningForTest(t, w)
	if _, err := w.ExecuteCommand(t.Context(), "/goal create Build two things"); err != nil {
		t.Fatal(err)
	}
	goal, err := w.manualGoal(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	const runID = "RUN-parallel-stop"
	p := plan.ExecutionPlan{ID: "PLAN-parallel-stop", ProjectID: rt.Marshal().CanonicalPlanProjectID(), Version: 1,
		State: plan.StateApproved, Mode: plan.ModeStandard, Goal: plan.BindGoal(goal)}
	if err := w.store.SavePlan(t.Context(), p, 0); err != nil {
		t.Fatal(err)
	}
	run := marshal.Run{PlanID: p.ID, PlanVersion: p.Version, State: marshal.Dispatching, Settings: marshal.DefaultSettings(),
		Tasks: []marshal.Task{{PlanTaskID: "one", State: marshal.Dispatched}, {PlanTaskID: "two", State: marshal.Dispatched}}}
	run.Settings.WorkMode = marshal.WorkModeManual
	seedMarshalRunForReceiptTest(t, w, runID, run)
	now := time.Now().UTC()
	for i, task := range []string{"one", "two"} {
		a := marshal.ManualAttempt{RequestID: "request-" + task, RunID: runID, TaskID: task, Stage: "build", Phase: "starting worker",
			Started: now.Add(-time.Duration(12+i) * time.Minute), Deadline: now.Add(48 * time.Minute)}
		if err := w.store.StartManualAttempt(t.Context(), w.runtime.ProjectID(), a); err != nil {
			t.Fatal(err)
		}
	}
	if got := len(w.runningManualAttempts(t.Context())); got != 2 {
		t.Fatalf("running attempts = %d, want 2", got)
	}
	if !w.stopCommandStopsManualAttempt("/marshal stop") {
		t.Fatal("a bare /marshal stop with two builds running was not answered")
	}
	if out := w.GetUIState().LastOutput; !strings.Contains(out, "Nothing was stopped") || !strings.Contains(out, "one build") || !strings.Contains(out, "two build") || !strings.Contains(out, "/marshal stop <task>") {
		t.Fatalf("bare stop with two builds = %q", out)
	}
	if !w.stopManualAttemptKey(KeyEvent{Type: KeyRune, Rune: 'X'}) || !strings.Contains(w.GetUIState().LastOutput, "Nothing was stopped") {
		t.Fatalf("Shift+X with two builds = %q", w.GetUIState().LastOutput)
	}
	if !w.stopCommandStopsManualAttempt("/marshal stop missing") || !strings.Contains(w.GetUIState().LastOutput, "No Manual step of missing") {
		t.Fatalf("stop of a task that is not building = %q", w.GetUIState().LastOutput)
	}
	if !w.stopCommandStopsManualAttempt("/marshal stop two") {
		t.Fatal("/marshal stop two was not taken as a stop of that build")
	}
	if got := w.manualBuildClock(runID, "one"); got != "12m of 1h00m" {
		t.Fatalf("build clock = %q, want 12m of 1h00m", got)
	}
	// Two builds of the run: two lanes, each with its own start.
	for _, task := range []string{"one", "two"} {
		mark := &manualBuildMark{runID: runID, task: task, provider: "codex", started: now}
		w.manualBuildsMu.Lock()
		if w.manualBuilds == nil {
			w.manualBuilds = map[*manualBuildMark]struct{}{}
		}
		w.manualBuilds[mark] = struct{}{}
		w.manualBuildsMu.Unlock()
	}
	lanes := w.manualBuildWorkers(runID, nil)
	if len(lanes) != 2 || lanes[0].ID == lanes[1].ID || lanes[0].TaskID == lanes[1].TaskID {
		t.Fatalf("lanes for two builds = %+v", lanes)
	}
}

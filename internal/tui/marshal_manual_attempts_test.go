package tui

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/Zen1th53/marshal/internal/app"
	"github.com/Zen1th53/marshal/internal/board/vm"
	"github.com/Zen1th53/marshal/internal/marshal"
	"github.com/Zen1th53/marshal/internal/plan"
	"github.com/Zen1th53/marshal/internal/webboard"
)

type blockingManualReviewer struct {
	app.MarshalModel
	started chan struct{}
}

func (m blockingManualReviewer) Review(ctx context.Context, _ marshal.Task, _ marshal.HandIn, _ marshal.Control) (marshal.Review, error) {
	m.started <- struct{}{}
	<-ctx.Done()
	return marshal.Review{}, ctx.Err()
}

func waitManualAttempt(t *testing.T, w *Workspace, run, request, outcome string) marshal.ManualAttempt {
	t.Helper()
	timer := time.NewTimer(10 * time.Second)
	defer timer.Stop()
	tick := time.NewTicker(10 * time.Millisecond)
	defer tick.Stop()
	for {
		for _, a := range w.manualAttempts(t.Context(), run) {
			// A stop is noted before it has settled. No outcome asks for a running attempt.
			if a.RequestID == request && a.Outcome == outcome && (outcome == "" || !a.Finished.IsZero()) {
				return a
			}
		}
		select {
		case <-timer.C:
			t.Fatalf("attempt %s never reached %q: %+v", request, outcome, w.manualAttempts(t.Context(), run))
		case <-tick.C:
		}
	}
}

func TestWebStopsManualReviewAndStaleStopDoesNotCancelRetry(t *testing.T) {
	w, rt := receiptTestWorkspace(t, "manual-stop-review")
	enableManualPlanningForTest(t, w)
	if _, err := w.ExecuteCommand(t.Context(), "/goal create Review the docs"); err != nil {
		t.Fatal(err)
	}
	goal, err := w.manualGoal(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	const runID = "RUN-review-stop"
	p := plan.ExecutionPlan{ID: "PLAN-review-stop", ProjectID: rt.Marshal().CanonicalPlanProjectID(), Version: 1,
		State: plan.StateApproved, Mode: plan.ModeStandard, Goal: plan.BindGoal(goal)}
	if err := w.store.SavePlan(t.Context(), p, 0); err != nil {
		t.Fatal(err)
	}
	run := marshal.Run{PlanID: p.ID, PlanVersion: p.Version, State: marshal.Reviewing, Settings: marshal.DefaultSettings(),
		Tasks: []marshal.Task{{PlanTaskID: "docs", State: marshal.HandedIn, ResultCommit: "result"}}}
	run.Settings.WorkMode = marshal.WorkModeManual
	service, _ := seedMarshalRunForReceiptTest(t, w, runID, run)
	if _, err := w.store.SetMarshalHandIn(t.Context(), runID, "docs", 1, marshal.HandIn{ResultCommit: "result"}); err != nil {
		t.Fatal(err)
	}
	reviewer := blockingManualReviewer{started: make(chan struct{}, 2)}
	service.Model = reviewer
	host, err := app.NewExecutionHost(rt)
	if err != nil {
		t.Fatal(err)
	}
	w.executionHost, w.executionClient = host, host
	t.Cleanup(func() { _ = host.Shutdown(context.Background()) })

	start := func(request string) {
		t.Helper()
		action := runTestAction(t, w, mustRunCapability(t, w, "manual/review"), request, webboard.SettingPayload{})
		if got := w.webWorkCommand(action); got.Status != "started" {
			t.Fatalf("review command: %+v", got)
		}
		select {
		case <-reviewer.started:
		case <-time.After(10 * time.Second):
			t.Fatalf("review did not start: %+v", runReceipt(t, w, action))
		}
	}
	stop := func(cap webboard.SettingCapability, n int, want string) {
		t.Helper()
		action := runTestAction(t, w, cap, fmt.Sprintf("%032x", n), webboard.SettingPayload{})
		if got := w.webWorkCommand(action); (got.Status == "done") != (want == "applied") {
			t.Fatalf("Stop command: %+v", got)
		}
		if r := runReceipt(t, w, action); r.Status != want {
			t.Fatalf("Stop receipt: %+v", r)
		}
	}
	const first, second = "00112233445566778899aabbccddeeff", "10112233445566778899aabbccddeeff"
	start(first)
	cap := mustRunCapability(t, w, "run/stop")
	if cap.AttemptID != boardWorkControlBinding || cap.Target.ID != w.sessionID {
		t.Fatalf("Stop is not bound to the Board session: %+v", cap)
	}
	a := waitManualAttempt(t, w, runID, first, "")
	if a.Phase != "reviewing hand-in" || !a.Deadline.After(a.Started) {
		t.Fatalf("running review: %+v", a)
	}
	frame := w.webBoardFrame()
	if len(frame.Tasks) != 1 || len(frame.Tasks[0].ManualAttempts) != 1 {
		t.Fatalf("Web task attempts: %+v", frame.Tasks)
	}
	terminal := strings.Join(renderHomePage(boardVisual{}, frame, homePageRun, &pageState{}, 120, 40), "\n")
	if !strings.Contains(terminal, "Stop") || !strings.Contains(terminal, "deadline") ||
		!strings.Contains(terminal, a.Deadline.Local().Format("15:04:05")) {
		t.Fatalf("terminal Activity did not show the deadline and Stop:\n%s", terminal)
	}
	stop(cap, 1, "applied")
	waitManualAttempt(t, w, runID, first, "stopped by owner")
	if p, _ := service.Snapshot(t.Context(), runID); p.Pause != nil || p.Tasks[0].State != marshal.HandedIn {
		t.Fatalf("stopped review changed hand-in: %+v", p)
	}
	// Wait for the first Web request to leave the governed edition's
	// existing terminal reservation before starting a distinct request.
	ticker := time.NewTicker(10 * time.Millisecond)
	defer ticker.Stop()
	timer := time.NewTimer(10 * time.Second)
	defer timer.Stop()
	for w.marshalStepRunning() {
		select {
		case <-ticker.C:
		case <-timer.C:
			t.Fatal("review did not release the workspace")
		}
	}
	start(second)
	stop(cap, 2, "refused")
	if a := waitManualAttempt(t, w, runID, second, ""); !a.Finished.IsZero() {
		t.Fatalf("stale Stop changed the new attempt: %+v", a)
	}
	if !w.stopManualAttemptKey(runeKey('X')) || !w.stopAsk.Load() {
		t.Fatal("first Shift+X must ask")
	}
	if !w.stopManualAttemptKey(KeyEvent{Type: KeyRune, Rune: 'X'}) {
		t.Fatal("terminal did not offer Stop")
	}
	waitManualAttempt(t, w, runID, second, "stopped by owner")
	frame = w.webBoardFrame()
	if !slices.ContainsFunc(frame.Activity, func(e vm.Event) bool { return strings.Contains(e.Text, "stopped by owner") }) {
		t.Fatalf("outcome missing from Activity: %+v", frame.Activity)
	}
}

func TestManualAttemptRestartMarksOrphanInterrupted(t *testing.T) {
	w, rt := receiptTestWorkspace(t, "manual-interrupted")
	settings := marshal.DefaultSettings()
	settings.WorkMode = marshal.WorkModeManual
	const runID = "RUN-orphan"
	_, _ = seedMarshalRunForReceiptTest(t, w, runID, marshal.Run{State: marshal.Reviewing, Settings: settings,
		Tasks: []marshal.Task{{PlanTaskID: "docs", State: marshal.HandedIn}}})
	now := time.Now()
	a := marshal.ManualAttempt{RequestID: "orphan", RunID: runID, TaskID: "docs", Stage: "review", Phase: "review",
		Started: now, Deadline: now.Add(time.Minute)}
	if err := w.store.StartManualAttempt(t.Context(), rt.ProjectID(), a); err != nil {
		t.Fatal(err)
	}
	w.Close()
	if err := rt.Close(); err != nil {
		t.Fatal(err)
	}
	reopened, err := app.Open(t.Context(), rt.ProjectRoot())
	if err != nil {
		t.Fatal(err)
	}
	defer reopened.Close()
	got, err := reopened.Store().ManualAttempts(t.Context(), reopened.ProjectID(), runID)
	if err != nil || len(got) != 1 || got[0].Outcome != "interrupted" || got[0].Finished.IsZero() ||
		!got[0].Started.Equal(a.Started) || !got[0].Deadline.Equal(a.Deadline) {
		t.Fatalf("reconciled attempt: %+v, %v", got, err)
	}
	stored, err := reopened.Store().GetMarshalRun(t.Context(), reopened.ProjectID(), runID)
	if err != nil || stored.Value.Tasks[0].State != marshal.HandedIn {
		t.Fatalf("restart changed an existing hand-in: %+v, %v", stored, err)
	}
}

func TestWebStopInterruptsManualCheckAndClose(t *testing.T) {
	for _, stage := range []string{"check", "close"} {
		t.Run(stage, func(t *testing.T) {
			w, rt := receiptTestWorkspace(t, "manual-stop-"+stage)
			enableManualPlanningForTest(t, w)
			if _, err := w.ExecuteCommand(t.Context(), "/goal create Verify the docs"); err != nil {
				t.Fatal(err)
			}
			goal, err := w.manualGoal(t.Context())
			if err != nil {
				t.Fatal(err)
			}
			ctx, err := w.manualOwner(t.Context())
			if err != nil {
				t.Fatal(err)
			}
			const runID, request = "RUN-check-close", "stage-attempt"
			p := plan.ExecutionPlan{ID: "PLAN-check-close", ProjectID: rt.Marshal().CanonicalPlanProjectID(), Version: 1,
				State: plan.StateApproved, Mode: plan.ModeStandard, Goal: plan.BindGoal(goal)}
			if err := w.store.SavePlan(ctx, p, 0); err != nil {
				t.Fatal(err)
			}
			run := marshal.Run{PlanID: p.ID, PlanVersion: p.Version, State: marshal.Verifying, Settings: marshal.DefaultSettings(),
				Tasks: []marshal.Task{{PlanTaskID: "docs", State: marshal.Merged}}}
			run.Settings.WorkMode = marshal.WorkModeManual
			service, rev := seedMarshalRunForReceiptTest(t, w, runID, run)
			ctx, cancel := context.WithTimeout(ctx, time.Minute)
			defer cancel()
			started := make(chan struct{}, 1)
			release := make(chan struct{})
			defer close(release)
			ctx = app.WithManualAttemptRequest(app.WithManualAttemptObserver(ctx, func() {
				started <- struct{}{}
				<-release
			}), request)
			done := make(chan error, 1)
			go func() {
				_, err := rt.ManualRunStage(ctx, service, runID, rev, stage, "")
				done <- err
			}()
			select {
			case <-started:
			case err := <-done:
				t.Fatalf("%s finished without starting an attempt: %v", stage, err)
			case <-time.After(5 * time.Second):
				t.Fatalf("%s did not start", stage)
			}
			a := waitManualAttempt(t, w, runID, request, "")
			deadline, _ := ctx.Deadline()
			if a.Stage != stage || a.TaskID != "" || a.Phase == "" || !a.Deadline.After(a.Started) || a.Deadline.After(deadline) {
				t.Fatalf("running %s: %+v", stage, a)
			}
			cap := mustRunCapability(t, w, "run/stop")
			if cap.Target.Kind != "run" || cap.Target.ID != w.sessionID || cap.AttemptID != boardWorkControlBinding {
				t.Fatalf("run Stop capability: %+v", cap)
			}
			stop := runTestAction(t, w, cap, "20112233445566778899aabbccddeeff", webboard.SettingPayload{})
			if result := w.webWorkCommand(stop); result.Status != "done" || runReceipt(t, w, stop).Status != "applied" {
				t.Fatalf("run Stop: %+v", result)
			}
			release <- struct{}{}
			if err := <-done; err == nil || !strings.Contains(err.Error(), "stopped by owner") {
				t.Fatalf("%s after Stop: %v", stage, err)
			}
			waitManualAttempt(t, w, runID, request, "stopped by owner")
		})
	}
}

func TestReleaseBoardShowsCompletedReviewVerdict(t *testing.T) {
	if !marshal.ManualSafeguardsOptional {
		t.Skip("advisory reviews are specific to default Manual")
	}
	w, rt := receiptTestWorkspace(t, "manual-review-verdict")
	const runID = "RUN-review-verdict"
	settings := marshal.DefaultSettings()
	settings.WorkMode = marshal.WorkModeManual
	run := marshal.Run{State: marshal.Reviewing, Settings: settings,
		Tasks: []marshal.Task{{PlanTaskID: "docs", State: marshal.HandedIn, ResultCommit: "reviewed-result"}}}
	service, _ := seedMarshalRunForReceiptTest(t, w, runID, run)
	if _, err := w.store.SetMarshalHandIn(t.Context(), runID, "docs", 1, marshal.HandIn{ResultCommit: "reviewed-result"}); err != nil {
		t.Fatal(err)
	}
	if _, err := w.store.SetMarshalReview(t.Context(), runID, "docs", 1, marshal.Review{Reviewer: service.Reviewer, Verdict: marshal.VerdictReturn}); err != nil {
		t.Fatal(err)
	}
	now := time.Now()
	if err := w.store.StartManualAttempt(t.Context(), rt.ProjectID(), marshal.ManualAttempt{
		RequestID: "review", RunID: runID, TaskID: "docs", Stage: "review", Phase: "reviewing hand-in", Started: now, Deadline: now.Add(time.Minute),
	}); err != nil {
		t.Fatal(err)
	}
	if err := w.store.FinishManualAttempt(t.Context(), rt.ProjectID(), "review", "completed", now.Add(time.Second)); err != nil {
		t.Fatal(err)
	}
	w.marshalPublish(w.marshalSession(), runID, newMarshalPanel(runID, "codex", run, ""))
	b := w.boardV2()
	if got := b.NowLine.FromYou; strings.Contains(got, "optional") || got != "docs: check not run: no check set — set a check (/marshal edit docs check …), or merge it as it is (/marshal merge docs)" {
		t.Errorf("From you after review = %q", got)
	}
	if !slices.ContainsFunc(b.Activity, func(e vm.Event) bool { return strings.Contains(e.Text, "review advises changes") }) {
		t.Errorf("Activity lacks the advisory verdict: %+v", b.Activity)
	}
}

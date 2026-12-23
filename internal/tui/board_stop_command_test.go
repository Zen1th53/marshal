package tui

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/Zen1th53/marshal/internal/app"
	"github.com/Zen1th53/marshal/internal/marshal"
	"github.com/Zen1th53/marshal/internal/plan"
	"github.com/Zen1th53/marshal/internal/webboard"
)

const stopWorkAnswer = "Stop requested. Worktrees, branches and hand-ins are kept."

// /marshal stop takes a task (the Board's Stop) or a chat order number. Any
// other argument gets one line naming both forms and stops nothing.
func TestMarshalStopTakesATaskOrAChatOrder(t *testing.T) {
	w, _ := receiptTestWorkspace(t, "stop-both-forms")
	enableManualPlanningForTest(t, w)
	if out, err := w.ExecuteCommand(t.Context(), "/marshal stop order-5"); err != nil || !strings.Contains(out, nothingRunsAnswer) {
		t.Fatalf("/marshal stop order-5 = %q, %v", out, err)
	}
	if out, err := w.ExecuteCommand(t.Context(), "/marshal stop #7"); out != "" || err == nil || !strings.Contains(err.Error(), "chat order #7 is no longer active") {
		t.Fatalf("/marshal stop #7 was not read as chat order 7: %q, %v", out, err)
	}
	for _, line := range []string{
		"/marshal stop order-5 order-6", "/marshal stop the last build",
		"/marshal stop #oops", "/marshal stop #", "/marshal stop order/5",
		"/marshal stop 99999999999999999999999",
	} {
		out, err := w.ExecuteCommand(t.Context(), line)
		if err == nil || !strings.Contains(err.Error(), stopUsage) || strings.Contains(out, nothingRunsAnswer) {
			t.Fatalf("%s = %q, %v; want the one-line usage", line, out, err)
		}
	}
	if !isPlainSentence(stopUsage) {
		t.Fatalf("usage is not one plain line the Board shows as is: %q", stopUsage)
	}
}

// /marshal stop typed on the Board while a Manual attempt runs used to wait
// in the command queue behind the very command it was meant to stop, and
// then answer "Nothing is running". It must stop the attempt at once, as
// the Home Stop shortcut does.
func TestBoardStopCommandStopsRunningManualBuild(t *testing.T) {
	w, rt := receiptTestWorkspace(t, "manual-stop-command")
	enableManualPlanningForTest(t, w)
	if _, err := w.ExecuteCommand(t.Context(), "/goal create Review the docs"); err != nil {
		t.Fatal(err)
	}
	goal, err := w.manualGoal(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	const runID = "RUN-stop-command"
	p := plan.ExecutionPlan{ID: "PLAN-stop-command", ProjectID: rt.Marshal().CanonicalPlanProjectID(), Version: 1,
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
	footer := func() string {
		line, _ := w.stopVisual(w.marshalPanel()).footerSpans(200)
		return StripANSI(line)
	}

	// Nothing runs: the Board does not offer the stop key, and /marshal
	// stop answers as it always did.
	if got := footer(); strings.Contains(got, manualStopKeyHint) {
		t.Fatalf("the stop key is shown while nothing runs: %q", got)
	}
	if got := w.marshalStop(); got != marshalNothingToStop {
		t.Fatalf("/marshal stop with nothing running = %q", got)
	}

	// The attempt is a real one that blocks in a model with no provider
	// behind it, so only a stop ends it.
	reviewer := blockingManualReviewer{started: make(chan struct{}, 2)}
	service.Model = reviewer
	host, err := app.NewExecutionHost(rt)
	if err != nil {
		t.Fatal(err)
	}
	w.executionHost, w.executionClient = host, host
	t.Cleanup(func() { _ = host.Shutdown(context.Background()) })

	// A Manual build runs: the footer names the key that stops it, and no
	// longer does once the build has ended.
	m := w.marshalSession()
	buildEnded := w.trackManualBuild(m, service, runID, "codex", "build", "docs")
	if got := footer(); !strings.Contains(got, "building docs") || !strings.Contains(got, manualStopKeyHint) {
		buildEnded()
		t.Fatalf("the stop key is not shown while a build runs: %q", got)
	}
	buildEnded()
	// What the build's command publishes when it returns.
	after, err := service.Snapshot(t.Context(), runID)
	if err != nil {
		t.Fatal(err)
	}
	w.marshalPublish(m, runID, newMarshalPanel(runID, "codex", after, "waiting for a Manual command"))
	if got := footer(); strings.Contains(got, manualStopKeyHint) {
		t.Fatalf("the stop key is still shown after the build ended: %q", got)
	}

	// Start the attempt, then hold the command lane as its command does.
	const request = "00112233445566778899aabbccddeeff"
	action := runTestAction(t, w, mustRunCapability(t, w, "manual/review"), request, webboard.SettingPayload{})
	if got := w.webWorkCommand(action); got.Status != "started" {
		t.Fatalf("review command: %+v", got)
	}
	select {
	case <-reviewer.started:
	case <-time.After(10 * time.Second):
		t.Fatalf("review did not start: %+v", runReceipt(t, w, action))
	}
	waitManualAttempt(t, w, runID, request, "")
	if _, ok := w.runningManualAttempt(t.Context()); !ok {
		t.Fatal("the running Manual attempt was not found")
	}

	w.uiEvents = make(chan func(), 64)
	pumped := make(chan struct{})
	stopPump := make(chan struct{})
	go func() {
		defer close(pumped)
		for {
			select {
			case fn := <-w.uiEvents:
				fn()
			case <-stopPump:
				return
			}
		}
	}()
	release := make(chan struct{})
	released := false
	t.Cleanup(func() {
		if !released {
			close(release)
		}
		w.clearCommandQueue()
		w.cancelCommand()
		for deadline := time.Now().Add(5 * time.Second); w.commandBusy.Load() && time.Now().Before(deadline); {
			time.Sleep(10 * time.Millisecond)
		}
		w.commandWG.Wait()
		close(stopPump)
		<-pumped
	})
	w.runCommandFunc(t.Context(), "/status", func(ctx context.Context) (string, error) {
		select {
		case <-release:
		case <-ctx.Done():
		}
		return "status command returned", nil
	})
	if !w.commandBusy.Load() {
		t.Fatal("the command lane is not held")
	}

	// The owner types /marshal stop while the command still runs.
	w.runCommand(t.Context(), "/marshal stop")
	w.commandQueueMu.Lock()
	queued := len(w.commandQueue)
	w.commandQueueMu.Unlock()
	if out := w.GetUIState().LastOutput; queued != 0 || strings.Contains(out, "Queued") {
		t.Fatalf("/marshal stop was queued behind the running command (%d waiting): %q", queued, out)
	}
	// The stop is requested at once: the attempt ends while the lane is
	// still held by the command that started it.
	waitManualAttempt(t, w, runID, request, "stopped by owner")
	if !w.commandBusy.Load() {
		t.Fatal("the command lane was released before the stop was seen")
	}
	answered := func() bool { return strings.Contains(w.GetUIState().LastOutput, stopWorkAnswer) }
	for deadline := time.Now().Add(10 * time.Second); !answered(); time.Sleep(10 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatalf("/marshal stop did not answer that the stop was requested: %q", w.GetUIState().LastOutput)
		}
	}

	// When the command ends, nothing queued runs and nothing says "Nothing
	// is running".
	close(release)
	released = true
	for deadline := time.Now().Add(10 * time.Second); w.commandBusy.Load(); time.Sleep(10 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatal("the command lane did not free")
		}
	}
	w.commandWG.Wait()
	if out := w.GetUIState().LastOutput; strings.Contains(out, "Nothing is running") {
		t.Fatalf("/marshal stop answered that nothing was running: %q", out)
	}
	for _, note := range w.noteList() {
		if strings.Contains(note.Text, "Nothing is running") || strings.Contains(note.Text, "Queued /marshal stop") {
			t.Fatalf("/marshal stop left a wrong note: %+v", note)
		}
	}
}

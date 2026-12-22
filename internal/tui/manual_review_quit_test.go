package tui

import (
	"strings"
	"testing"
	"time"

	"github.com/Zen1th53/marshal/internal/app"
	"github.com/Zen1th53/marshal/internal/board/vm"
	"github.com/Zen1th53/marshal/internal/marshal"
	"github.com/Zen1th53/marshal/internal/plan"
	"github.com/Zen1th53/marshal/internal/webboard"
)

// runningManualReviewBoard is a Manual run whose hand-in "docs" is being
// reviewed in this terminal, started the way the Board's button starts it.
func runningManualReviewBoard(t *testing.T, runID string) (*Workspace, *app.Runtime, *app.MarshalService) {
	t.Helper()
	w, rt := receiptTestWorkspace(t, "manual-review-quit")
	enableManualPlanningForTest(t, w)
	if _, err := w.ExecuteCommand(t.Context(), "/goal create Review the docs"); err != nil {
		t.Fatal(err)
	}
	goal, err := w.manualGoal(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	p := plan.ExecutionPlan{ID: "PLAN-" + runID, ProjectID: rt.Marshal().CanonicalPlanProjectID(), Version: 1,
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
	reviewer := blockingManualReviewer{started: make(chan struct{}, 1)}
	service.Model = reviewer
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
	return w, rt, service
}

// The quit question says what would be cut off, not only that something runs.
func TestQuitQuestionNamesTheRunningReview(t *testing.T) {
	w, _, _ := runningManualReviewBoard(t, "RUN-quit-review")
	t.Setenv("TMUX", "")
	t.Setenv("MARSHAL_TEST_FORCE_TMUX", "")
	w.homeBoard = true
	w.requestQuit(t.Context())
	kind, hold := w.quitAsking()
	if kind != quitAskStop {
		t.Fatalf("quit question = %v, want stop", kind)
	}
	if s := quitAskStatus(kind, hold); !strings.Contains(s, "The review of docs is running here") || !strings.HasPrefix(s, "Esc stays.") || !strings.Contains(s, "leave with q") {
		t.Fatalf("quit question = %q", s)
	}
	// Leaving anyway is refused with the same name, and nothing is stopped.
	if w.handleTerminalKey(t.Context(), KeyEvent{Type: KeyEnter}) {
		t.Fatal("Enter left the terminal while the review runs")
	}
	if got := quitOutput(w); !strings.Contains(got, "The review of docs is running here") {
		t.Fatalf("answer to leaving = %q", got)
	}
	if reviews, _ := w.runningManualReviews(w.marshalPanel()); !reviews["docs"] {
		t.Fatal("the quit question stopped the review")
	}
}

// Closing Marshal under a running review says so on the task, and offers the
// review again rather than another provider: no provider refused anything.
func TestClosingMarshalDuringAReviewOffersItAgain(t *testing.T) {
	const runID = "RUN-close-review"
	w, _, service := runningManualReviewBoard(t, runID)
	w.Close()
	run, err := service.Snapshot(t.Context(), runID)
	if err != nil {
		t.Fatal(err)
	}
	task := run.Tasks[0]
	wait := task.PendingReviewWait(app.MarshalReviewAttempt(task))
	if task.State != marshal.HandedIn || wait == nil || wait.Provider != "" || !strings.Contains(wait.Description(), "Marshal was closed") {
		t.Fatalf("after closing: state %s, review %+v", task.State, wait)
	}
	row := vm.Task{ID: "docs"}
	projectReviewWait(flowIn{run: run, panel: newMarshalPanel(runID, "codex", run, ""), reviewProviders: []string{"claude", "codex"}}, task, &row)
	if row.ReviewWait == nil {
		t.Fatal("the Board does not show the stopped review")
	}
	options := strings.Join(reviewWaitOptions(row), "\n")
	if !strings.Contains(options, "/marshal review docs") || strings.Contains(options, "review provider") || strings.Contains(options, "Switch to") {
		t.Fatalf("options after the closed review = %q", options)
	}
	for _, provider := range row.ReviewWait.Providers {
		t.Errorf("the Web Board is told to offer %s", provider)
	}
}

// A provider that could not start the review is still answered with the
// providers that can.
func TestReviewProviderWaitStillOffersOtherProviders(t *testing.T) {
	run := marshal.Run{State: marshal.Reviewing, Settings: marshal.DefaultSettings()}
	run.Settings.WorkMode = marshal.WorkModeManual
	task := marshal.Task{PlanTaskID: "docs", State: marshal.HandedIn, ResultCommit: "result"}
	for name, wait := range map[string]marshal.ReviewWait{
		"no room":    {Provider: "codex", Reason: "no room"},
		"it crashed": {Reason: "could not run: exit status 1"},
	} {
		wait.Attempt, wait.Commit = app.MarshalReviewAttempt(task), "result"
		task.ReviewWait = &wait
		run.Tasks = []marshal.Task{task}
		row := vm.Task{ID: "docs"}
		projectReviewWait(flowIn{run: run, reviewProviders: []string{"claude", "codex"}}, task, &row)
		if row.ReviewWait == nil {
			t.Fatalf("%s: no review wait projected", name)
		}
		if options := strings.Join(reviewWaitOptions(row), "\n"); !strings.Contains(options, "Switch to claude") || strings.Contains(options, "/marshal review docs") {
			t.Errorf("%s: options = %q", name, options)
		}
	}
}

//go:build linux

package tui

import (
	"strings"
	"testing"
	"time"

	"github.com/Zen1th53/marshal/internal/app/control"
	"github.com/Zen1th53/marshal/internal/marshal"
	boardmodel "github.com/Zen1th53/marshal/internal/tui/board/model"
)

// /status says how many tasks run and names the other kinds only when there are some.
func TestStatusCountsTheKindsOfOpenTasks(t *testing.T) {
	task := func(id string, state boardmodel.TaskState) boardmodel.TaskRow {
		return boardmodel.TaskRow{ID: id, State: state}
	}
	manual := boardmodel.Board{ManualReviewing: map[string]bool{"r": true}, CheckFailed: map[string]bool{"f": true}, Tasks: []boardmodel.TaskRow{
		task("w", boardmodel.TaskWorking), task("r", boardmodel.TaskReview), task("b", boardmodel.TaskReview), task("a", boardmodel.TaskAccepted), task("f", boardmodel.TaskReview)}}
	for name, c := range map[string]struct {
		b    boardmodel.Board
		want string
	}{
		"nothing": {boardmodel.Board{}, "0 running"},
		"Auto":    {boardmodel.Board{Tasks: []boardmodel.TaskRow{task("w", boardmodel.TaskWorking), task("x", boardmodel.TaskWorking), task("r", boardmodel.TaskReview)}}, "2 running · 1 in review"},
		"Manual":  {manual, "1 running · 1 in review · 2 built · 1 with a failed check"},
	} {
		if got := plainTaskWork(c.b); got != c.want {
			t.Errorf("%s: %q, want %q", name, got, c.want)
		}
	}
}

// /inspect task knows a task by its name in the run on the Board.
func TestInspectATaskOfTheRunOnTheBoard(t *testing.T) {
	w, _ := receiptTestWorkspace(t, "inspect-run-task")
	run := marshal.Run{State: marshal.Reviewing, Tasks: []marshal.Task{
		{PlanTaskID: "order-1", Title: "Write the export", Worker: "codex", State: marshal.HandedIn, Files: []string{"export.go", "export_test.go"}, ResultCommit: "c0ffee"},
		{PlanTaskID: "order-2", Title: "Write the notes", State: marshal.Queued}}}
	w.setMarshalPanel(newMarshalPanel("RUN-inspect", "codex", run, "running"))
	got, err := w.ExecuteCommand(t.Context(), "/inspect task order-1")
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"TASK order-1", "Write the export", string(marshal.HandedIn), "codex", "export.go, export_test.go", "c0ffee", "RUN-inspect"} {
		if !strings.Contains(got, want) {
			t.Errorf("no %q in:\n%s", want, got)
		}
	}
	got, err = w.ExecuteCommand(t.Context(), "/inspect task order-2")
	if err != nil || strings.Contains(got, "Worker:") || strings.Contains(got, "Files:") || strings.Contains(got, "Result:") {
		t.Errorf("a task that did not start: %v\n%s", err, got)
	}
	if got, err := w.ExecuteCommand(t.Context(), "/inspect task order-9"); err != nil || !strings.Contains(got, "No task found") {
		t.Errorf("a task that is not there: %q, %v", got, err)
	}
}

// With nothing left there is no "you can go on": the choice is to wait, until
// the reset when its time is known, or another engine.
func TestLimitCardWithNothingLeft(t *testing.T) {
	now := time.Date(2026, 5, 4, 12, 0, 0, 0, time.UTC)
	for name, c := range map[string]struct {
		low    limitLow
		labels []string
		note   string
	}{
		"alone, reset known":   {limitLow{provider: "claude", window: "5h", resets: now.Add(140 * time.Minute)}, []string{"wait until 14:20"}, "No other engine is ready"},
		"alone, reset unknown": {limitLow{provider: "claude", window: "weekly"}, []string{"wait"}, "Its reset time is not known."},
		"another engine":       {limitLow{provider: "claude", window: "5h", next: "codex", nextKnown: true}, []string{"continue on codex", "wait"}, "continue on codex with the same conversation"},
	} {
		d := limitLowDecision(c.low, now)
		if !strings.Contains(d.card.Title, "is at 100% of") || strings.Contains(d.card.Summary, "You can go on") || !strings.Contains(d.card.Summary, c.note) {
			t.Errorf("%s: %q %q", name, d.card.Title, d.card.Summary)
		}
		var labels []string
		for _, choice := range decisionChoices(d) {
			labels = append(labels, choice.Label)
		}
		if strings.Join(labels, "|") != strings.Join(c.labels, "|") {
			t.Errorf("%s: choices %q", name, labels)
		}
	}
}

// An attached window reads an expired sign-in from its host.
func TestExpiredSignInOfTheHostReachesAnAttachedWindow(t *testing.T) {
	const want = "T1: Renew the sign-in."
	w := consoleStatusWorkspace(t)
	w.AttachExecutionClient(&restartingHost{hub: control.NewHub("one", 32), epoch: "one"})
	host := func(signIn string) {
		w.attached.mu.Lock()
		w.attached.view = hostView{Host: "one", Faults: hostedFaults{SignIn: signIn}}
		w.attached.mu.Unlock()
	}
	host(want)
	if got := w.signInExpiredNow(); got != want {
		t.Fatalf("the window says %q", got)
	}
	host("")
	if got := w.signInExpiredNow(); got != "" {
		t.Fatalf("still asked after the host's worker ended: %q", got)
	}
}

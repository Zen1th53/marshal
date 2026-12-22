package tui

import (
	"strings"
	"testing"

	"github.com/Zen1th53/marshal/internal/app"
	"github.com/Zen1th53/marshal/internal/marshal"
)

func sessionRun(w *Workspace, runID string) *marshalSession {
	m := w.marshalSession()
	m.mu.Lock()
	m.runID, m.service = runID, w.runtime.Marshal()
	m.mu.Unlock()
	return m
}

// A run an older version left open behind a closed one keeps the work mode
// locked. /marshal close names it, ends it on the second call and only then
// says that nothing is left.
func TestMarshalCloseFindsAnEarlierOpenRun(t *testing.T) {
	ws, ctx := closeTestWorkspace(t)
	closeTestRun(t, ws, ctx, "RUN-old", marshal.Verifying)
	closeTestRun(t, ws, ctx, "RUN-new", marshal.Closed)
	sessionRun(ws, "RUN-new")
	service := ws.runtime.Marshal()
	settings, err := service.Store.GetMarshalSettings(ctx, service.ProjectID)
	if err != nil {
		t.Fatal(err)
	}
	settings.Value.WorkMode = marshal.WorkModeManual
	if _, err := service.Store.SetMarshalSettings(ctx, service.ProjectID, settings.Value, settings.Revision); err == nil {
		t.Fatal("fixture: the open run does not lock the work mode")
	}
	reply, err := ws.marshalClose(ctx)
	if err != nil || !strings.Contains(reply, "RUN-old") || !strings.HasSuffix(reply, closeAgainLine) {
		t.Fatalf("first close: %q %v", reply, err)
	}
	if got := closeTestState(t, ws, ctx, "RUN-old"); got.State != marshal.Verifying {
		t.Fatalf("the first close already ended the run: %s", got.State)
	}
	reply, err = ws.marshalClose(ctx)
	if err != nil || !strings.HasPrefix(reply, "The earlier run is closed without delivering") {
		t.Fatalf("second close: %q %v", reply, err)
	}
	if strings.Contains(reply, "integration") {
		t.Fatalf("a branch is named although nothing was merged: %q", reply)
	}
	if got := closeTestState(t, ws, ctx, "RUN-old"); got.State != marshal.Closed || got.DeliveryKind != app.DeliveryNotDelivered {
		t.Fatalf("the earlier run: %s %q", got.State, got.DeliveryKind)
	}
	if _, err := service.Store.SetMarshalSettings(ctx, service.ProjectID, settings.Value, settings.Revision); err != nil {
		t.Fatalf("the work mode stayed locked: %v", err)
	}
	if reply, err := ws.marshalClose(ctx); err != nil || reply != "Nothing to close: the last run is already closed." {
		t.Fatalf("third close: %q %v", reply, err)
	}
}

// A run whose changed plan waits for approval has work behind it: closing it
// closes it, instead of "no work has started".
func TestMarshalCloseWhileTheChangedPlanWaits(t *testing.T) {
	ws, ctx := closeTestWorkspace(t)
	closeTestRun(t, ws, ctx, "RUN-changing", marshal.Verifying)
	service := ws.runtime.Marshal()
	record, err := service.Store.GetMarshalRun(ctx, service.ProjectID, "RUN-changing")
	if err != nil {
		t.Fatal(err)
	}
	run := record.Value
	run.State, run.AmendmentPendingResume = marshal.Drafting, true
	run.PendingAmendment = &marshal.PausedPlanDraft{SourcePlanVersion: run.PlanVersion}
	run.Pause = &marshal.Pause{Code: marshal.CodeOwnerChange, Action: marshal.PauseUsePlan, Reason: "You asked for a change before delivery."}
	if _, err := service.Store.SetMarshalRun(ctx, service.ProjectID, "RUN-changing", run, record.Revision); err != nil {
		t.Fatal(err)
	}
	sessionRun(ws, "RUN-changing")
	reply, err := ws.marshalClose(ctx)
	if err != nil || !strings.HasPrefix(reply, "Run closed without delivering.") {
		t.Fatalf("close: %q %v", reply, err)
	}
	if got := closeTestState(t, ws, ctx, "RUN-changing"); got.State != marshal.Closed || got.PendingAmendment != nil {
		t.Fatalf("after the close: %+v", got)
	}
}

// Pausing a paused run stops nothing and must not say that it did.
func TestPauseOnAPausedRunSaysSo(t *testing.T) {
	ws, ctx := closeTestWorkspace(t)
	closeTestRun(t, ws, ctx, "RUN-paused", marshal.AwaitingUser)
	service := ws.runtime.Marshal()
	record, err := service.Store.GetMarshalRun(ctx, service.ProjectID, "RUN-paused")
	if err != nil {
		t.Fatal(err)
	}
	record.Value.Pause = &marshal.Pause{Code: marshal.CodeRunStalled, Reason: "the run stopped making progress", ResumeState: marshal.Reviewing, Action: marshal.PauseResume}
	if _, err := service.Store.SetMarshalRun(ctx, service.ProjectID, "RUN-paused", record.Value, record.Revision); err != nil {
		t.Fatal(err)
	}
	sessionRun(ws, "RUN-paused")
	out, err := ws.ExecuteCommand(ctx, "/marshal pause")
	if err != nil || !strings.Contains(out, "already paused") || strings.Contains(out, "Stop requested") {
		t.Fatalf("/marshal pause on a paused run: %q %v", out, err)
	}
	if got := closeTestState(t, ws, ctx, "RUN-paused"); got.State != marshal.AwaitingUser || got.Pause == nil {
		t.Fatalf("the answer changed the run: %+v", got)
	}
}

// The change card says what each affected task is doing, also after the run
// moved on while the card was open.
func TestChangeCardTellsEachTaskState(t *testing.T) {
	for _, c := range []struct {
		tally heldTally
		want  string
	}{
		{heldTally{notStarted: 1}, "I paused 1 affected task."},
		{heldTally{running: 2}, "The affected tasks are already running; they will finish first."},
		{heldTally{running: 1}, "The affected task is already running; it will finish first."},
		{heldTally{merged: 1}, "The affected task is already merged. The change is built on top of it."},
		{heldTally{merged: 3}, "The affected tasks are already merged. The change is built on top of them."},
		{heldTally{review: 1}, "The affected task is already built and in review."},
		{heldTally{accepted: 1}, "The affected task is already accepted and will be merged."},
		{heldTally{stopped: 1}, "The affected task is stopped and not running."},
		{heldTally{cancelled: 1}, "The affected task is cancelled."},
		{heldTally{notStarted: 2, running: 1, merged: 1}, "I paused 2 affected tasks. 1 is already running and will finish first. 1 is already merged; the change is built on top."},
	} {
		if got := changeHoldHeadline(c.tally); got != c.want {
			t.Errorf("%+v:\n got %q\nwant %q", c.tally, got, c.want)
		}
	}
	w, _ := changeChatWorkspace(t, []taskSpec{{"a", marshal.Merged}, {"b", marshal.Queued}})
	hold, _ := parseMarshalProposal(holdProposalLine(`["a"]`, "say it differently"))
	w.applyHold(hold)
	card := w.currentChange()
	if card == nil {
		t.Fatal("no change card")
	}
	d := changeDecision(*card, nil, "⏎").card
	if strings.Contains(d.Summary, "running") || !strings.Contains(d.Summary, "already merged") || strings.Contains(d.Lines[0].Text, "releases the paused tasks") {
		t.Fatalf("card of a merged task: %q / %q", d.Summary, d.Lines[0].Text)
	}
	hold, _ = parseMarshalProposal(holdProposalLine(`["b"]`, "say it differently"))
	w.applyHold(hold)
	moved := marshal.Run{Tasks: []marshal.Task{{PlanTaskID: "b", State: marshal.Accepted}}}
	if got := changeDecision(*w.currentChange(), &moved, "⏎").card.Summary; got != "The affected task is already accepted and will be merged." {
		t.Fatalf("the card kept the state it was opened with: %q", got)
	}
}

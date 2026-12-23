//go:build linux

package tui

import (
	"strings"
	"testing"
	"time"

	"github.com/Zen1th53/marshal/internal/events"
	"github.com/Zen1th53/marshal/internal/marshal"
	"github.com/Zen1th53/marshal/internal/webboard"
)

func TestReworkCardChoices(t *testing.T) {
	for _, draft := range []bool{false, true} {
		w, tr := waitingConsole(t, true)
		w.boardSettings.workMode, w.boardSettings.chooseWorkMode = string(marshal.WorkModeAuto), false
		run := marshal.Run{State: marshal.AwaitingUser, PlanID: "plan", PlanVersion: 2, Settings: marshal.DefaultSettings(),
			Pause: &marshal.Pause{Code: marshal.CodeGovernedRework, TaskID: "docs", Reason: "Task docs reached its rework limit.", Action: marshal.PauseUsePlan, NoticeID: "notice"},
			Tasks: []marshal.Task{{PlanTaskID: "docs", State: marshal.Reassigned, Title: "Write docs", Worker: "codex"}}}
		run.Settings.WorkMode = marshal.WorkModeAuto
		label := "Request an amended plan"
		if draft {
			run.State = marshal.Drafting
			run.AmendmentPendingResume = true
			run.PendingAmendment = &marshal.PausedPlanDraft{SourcePlanVersion: 1, Tasks: []marshal.Task{{PlanTaskID: "docs", Title: "Correct examples"}}}
			label = "Approve amended plan"
		}
		p := newMarshalPanel("run", "codex", run, "")
		p.Board.Events = []events.Event{{TaskID: "docs", Type: events.EventTypeMarshalTaskReassigned, Data: map[string]any{"reason": "Missing examples. " + strings.Repeat("more ", 50) + "last detail"}}}
		w.setMarshalPanel(p)
		z, ok := w.v2PauseNow(time.Now())
		if !ok || !strings.Contains(z.card.Cause, "Missing examples") || strings.Contains(z.card.Cause, "last detail") || !strings.Contains(z.detail, "last detail") {
			t.Errorf("draft=%v reason %+v / %s", draft, z.card, z.detail)
		}
		q := w.attentionQueue()
		if len(q.items) != 1 {
			t.Errorf("draft=%v got %d cards", draft, len(q.items))
			continue
		}
		for _, s := range []string{label, "Tell the Marshal", "Drop task", "Stop", "Full reason"} {
			found := false
			for _, c := range q.items[0].Card.Choices {
				if strings.Contains(c.Label, s) && q.supports(q.items[0].ID(), c) && webboard.PauseOp(c.Key) != "" {
					found = true
				}
			}
			if !found {
				t.Errorf("missing %s in %+v", s, q.items[0].Card.Choices)
			}
		}
		for _, button := range []string{label, "Full reason", "Tell the Marshal", "Drop task", "Stop"} {
			row, col := cellOf(t, w, 120, 40, button, 0)
			if h, ok := w.boardHits.at(row-1, col-1); !ok || h.kind != hitRework {
				t.Fatalf("no mouse target for %s", button)
			}
		}
		row, col := cellOf(t, w, 120, 40, "Full reason", 0)
		if !click(w, row, col) || w.consoleMount.attention.fullReason != q.items[0].ID() {
			t.Fatal("one click did not expand the reason")
		}
		waitingFrame(w, 120, 40)
		waitingPress(w, "d")
		if w.consoleMount.attention.fullReason == q.items[0].ID() {
			t.Fatal("the detail key did not collapse the reason")
		}
		frame := webCard(t, w)
		if frame.Decision != nil || frame.Paused == nil {
			t.Fatal("web did not show a single pause")
		}
		card := webboard.CardID(frame)
		details := webboard.Action{Kind: "decide", Card: card, Revision: card, Choice: "pause/details"}
		if result, _, _ := w.webCardAction(frame, details); result.Status != "done" || !strings.Contains(result.Text, "last detail") {
			t.Errorf("web reason %+v", result)
		}
		if !draft {
			row, col = cellOf(t, w, 120, 40, label, 0)
			if !click(w, row, col) {
				t.Fatal("request click was ignored")
			}
			pumpUntil(t, w, "amendment request", func() bool {
				return strings.Contains(strings.Join(tr.sentTurns(), "\n"), "amended plan for task docs")
			})
		} else {
			p.run.PendingAmendment.Tasks[0].Title = "Different work"
			details.Choice = "pause/continue"
			if result, _, _ := w.webCardAction(frame, details); result.Status != "stale" {
				t.Errorf("changed draft %+v", result)
			}
			changed, _ := w.v2PauseNow(time.Now())
			if changed.enter.binding == z.enter.binding {
				t.Error("approval did not bind the draft")
			}
		}
	}
}

func TestReworkCommandsKeepOneCard(t *testing.T) {
	w, ctx := closeTestWorkspace(t)
	const id = "RUN-rework"
	closeTestRun(t, w, ctx, id, marshal.Drafting)
	storedRun(t, w, id, func(run *marshal.Run) {
		run.Settings.WorkMode = marshal.WorkModeAuto
		run.Pause = &marshal.Pause{Code: marshal.CodeGovernedRework, TaskID: "docs", Reason: "Task docs reached its rework limit.", Action: marshal.PauseUsePlan, NoticeID: "notice"}
		run.Tasks = []marshal.Task{{PlanTaskID: "docs", State: marshal.Reassigned, Mode: marshal.Governed}}
		run.AmendmentPendingResume = true
		run.PendingAmendment = &marshal.PausedPlanDraft{SourcePlanVersion: 1, Tasks: []marshal.Task{{PlanTaskID: "docs", Title: "Correct examples"}}}
	})
	sessionRun(w, id)
	w.setMarshalPanel(newMarshalPanel(id, "claude", closeTestState(t, w, ctx, id), ""))
	if _, err := w.marshalUsePlan(ctx); err == nil || !strings.Contains(err.Error(), "Approve amended plan") {
		t.Fatalf("no way forward: %v", err)
	}
	if editionExtreme {
		if out, err := w.marshalApprove(ctx); err != nil || !strings.Contains(out, "Approve amended plan") || strings.Contains(out, "popup") {
			t.Fatalf("typed approve %q, %v", out, err)
		}
	}
	if err := w.queueMarshalRunProposal(marshalProposal{action: "approve"}); err == nil || !strings.Contains(err.Error(), "Approve amended plan") {
		t.Fatalf("duplicate proposal %v", err)
	}
	if len(w.permissions.queue.Take(false)) != 0 {
		t.Error("timed approval queued")
	}
}

func TestReworkExplicitRetryKeepsItsAction(t *testing.T) {
	w, _ := waitingConsole(t, true)
	run := marshal.Run{State: marshal.AwaitingUser, Settings: marshal.DefaultSettings(),
		Pause: &marshal.Pause{TaskID: "docs", Code: marshal.CodeReworkLimit, Reason: "Task docs reached its rework limit.", Action: marshal.PauseRetryTask},
		Tasks: []marshal.Task{{PlanTaskID: "docs", State: marshal.Escalated}}}
	run.Settings.WorkMode = marshal.WorkModeAuto
	w.setMarshalPanel(newMarshalPanel("run", "codex", run, ""))
	z, ok := w.v2PauseNow(time.Now())
	if !ok || z.needsReworkPlan() || z.enter.action != marshal.PauseRetryTask || !strings.Contains(z.enter.verb, "Retry task docs") {
		t.Fatalf("lost retry: %+v", z.enter)
	}
}

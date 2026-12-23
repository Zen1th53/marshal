package tui

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/Zen1th53/marshal/internal/app"
	"github.com/Zen1th53/marshal/internal/board/vm"
	"github.com/Zen1th53/marshal/internal/events"
	"github.com/Zen1th53/marshal/internal/marshal"
)

const pauseRework = "rework"
const reworkReady = "Review the amended plan on the rework card. Choose Approve amended plan to resume."

func reworkDraft(run marshal.Run) bool {
	return run.State == marshal.Drafting && run.ReworkDropTask() != ""
}

func reworkReason(p *MarshalPanel, id string) string {
	for i := len(p.Board.Events) - 1; i >= 0; i-- {
		e := p.Board.Events[i]
		if e.TaskID != id {
			continue
		}
		switch e.Type {
		case events.EventTypeMarshalTaskReturned, events.EventTypeMarshalTaskReassigned, events.EventTypeMarshalEscalated:
			if reason, _ := e.Data["reason"].(string); strings.TrimSpace(reason) != "" {
				return reason
			}
		}
	}
	t, _ := runTask(p.run, id)
	return firstSet(t.HandInNote, t.BuildFailure, t.OwnerCheckLine, p.run.Pause.Detail)
}

func (w *Workspace) reworkCard(p *MarshalPanel, z *v2Pause, c *vm.Paused) {
	c.Kind = pauseRework
	c.Title = "Paused · rework limit"
	id := cleanBoard(z.dropTask)
	z.detail = strings.TrimSpace(w.redactedLabel(app.RedactApprovalText(reworkReason(p, z.dropTask))))
	c.Cause = "Task " + id + " reached its rework limit without a recorded reason."
	if z.detail != "" {
		line := strings.Join(strings.Fields(firstLine(z.detail)), " ")
		if s, _, ok := strings.Cut(line, ". "); ok {
			line = s + "."
		}
		if r := []rune(line); len(r) > 160 {
			line = string(r[:159]) + "…"
		}
		c.Cause = "Task " + id + " failed — " + line
	}
	switch {
	case c.AmendedPlanReady:
		z.enter.verb = "Resume with amended plan"
		c.Will = "The amended plan is approved. Resume to continue on the merged work."
	case reworkDraft(p.run):
		z.enter.action = marshal.PauseUsePlan
		z.draft = planPreviewOf(p.run)
		c.Binding += "/" + z.draft.Digest
		z.enter.verb = "Approve amended plan and resume"
		c.Will = fmt.Sprintf("Revision %d keeps merged work. Review tasks and checks in Plan.", p.run.PlanVersion)
		if task, ok := runTask(marshal.Run{Tasks: p.run.PlanReviewTasks()}, z.dropTask); ok {
			summary := firstSet(task.Instructions, strings.Join(task.Criteria, " "), task.Title)
			c.Will += " " + Truncate(cleanBoard(w.redactedLabel(app.RedactApprovalText(summary))), 180)
		} else {
			c.Will += " It removes " + id + "."
		}
		if r := w.runReadiness(p.run); r.NeedsConfirmation {
			warning, _ := approvalGuaranteeText("", "", r)
			c.Will += warning
		}
	case p.run.Pause.Action == marshal.PauseRetryTask:
		z.enter.verb = "Retry task " + id + " and resume"
		c.Will = "Try the task again or tell the Marshal how to change the plan."
	default:
		z.enter.action = marshal.PauseUsePlan
		z.enter.verb = "Request an amended plan"
		c.Will = "The Marshal will propose a change for you to review."
	}
	c.Actions = []vm.Key{{Key: "y", Label: z.enter.verb}, {Key: "t", Label: "Tell the Marshal what to change"}, {Key: "k", Label: "Drop task " + id + " and revise the plan"}}
	if z.detail != "" {
		c.Actions = append(c.Actions, vm.Key{Key: "d", Label: "Full reason"})
	}
}

func (z v2Pause) needsReworkPlan() bool {
	return z.card.Kind == pauseRework && z.enter.action == marshal.PauseUsePlan && !z.card.AmendedPlanReady
}

func (w *Workspace) continueRework(ctx context.Context, z v2Pause) (string, error) {
	if z.draft != nil {
		return w.decidePlanFromYou(ctx, v2Decision{kind: decisionPlan, card: vm.Decision{Resume: true, Plan: z.draft}}, true)
	}
	if !w.nativeChatActive() {
		return "", errors.New("Open the Marshal chat before requesting an amended plan.")
	}
	prompt := "The owner requests an amended plan for task " + z.dropTask + ". Read the latest return reasons, correct the task definition and publish the revised plan for owner review. Keep the merged work."
	if editionExtreme {
		prompt += " Read the current project context with marshal_project_contract_context before publishing the draft."
	}
	w.sayAs(ctx, marshalNotePrefix+prompt, true)
	return "Asked the Marshal for an amended plan.", nil
}

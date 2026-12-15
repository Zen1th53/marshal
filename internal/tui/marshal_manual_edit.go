package tui

import (
	"context"
	"errors"
	"strings"
	"time"

	"github.com/Zen1th53/marshal/internal/app"
	"github.com/Zen1th53/marshal/internal/marshal"
)

// manualEditUsage lists the Board commands that change a Manual task's
// contract: what its worker is told and what its hand-in is checked against.
const manualEditUsage = `  /marshal files <task> <file>...  Let the task change these files too (-file removes one)
  /marshal criteria <task> <c1; c2>  Replace the task's acceptance criteria
  /marshal note <task> <text>      Add a note to the task's instructions
  /marshal after <task> <t>...|none  Set the tasks it waits for (none: build it any time)
  /marshal edit <task> check <command>  Change the check of a task that is not merged
`

// manualEditCommand parses a Board edit command for a Manual task.
func (w *Workspace) manualEditCommand(ctx context.Context, sub string, args []string) (string, error) {
	if sub == "edit" {
		// /marshal edit <task> check <command>: the task keeps its hand-in
		// and only its check changes.
		if len(args) < 3 || !strings.EqualFold(args[1], "check") || strings.TrimSpace(strings.Join(args[2:], " ")) == "" {
			return "", errors.New("usage: /marshal edit <task> check <command>")
		}
		reply, err := w.manualEditTask(ctx, args[0], app.ManualTaskEdit{Check: strings.Join(args[2:], " ")})
		if err == nil {
			w.checkCheckoutNotice.Do(func() { reply += "\n" + checkCheckoutNote })
		}
		return reply, err
	}
	if len(args) < 2 {
		return "", errors.New("usage: /marshal " + sub + " <task> <" + map[string]string{"files": "file...", "criteria": "c1; c2", "note": "text", "after": "task...|none"}[sub] + ">")
	}
	var edit app.ManualTaskEdit
	switch sub {
	case "files":
		for _, f := range args[1:] {
			if name, remove := strings.CutPrefix(f, "-"); remove {
				edit.RemoveFiles = append(edit.RemoveFiles, name)
			} else {
				edit.AddFiles = append(edit.AddFiles, strings.TrimPrefix(f, "+"))
			}
		}
	case "criteria":
		edit.Criteria = []string{}
		for _, c := range strings.Split(strings.Join(args[1:], " "), ";") {
			if c = strings.TrimSpace(c); c != "" {
				edit.Criteria = append(edit.Criteria, c)
			}
		}
	case "note":
		edit.Note = strings.Join(args[1:], " ")
	case "after":
		edit.SetDependsOn, edit.DependsOn = true, []string{}
		for _, dep := range args[1:] {
			for _, d := range strings.Split(dep, ",") {
				if d = strings.TrimSpace(d); d != "" && !strings.EqualFold(d, "none") {
					edit.DependsOn = append(edit.DependsOn, d)
				}
			}
		}
	}
	return w.manualEditTask(ctx, args[0], edit)
}

// manualEditTask applies the owner's edit to a task of the current Manual
// run (or of the run a "run/task" name selects) and publishes the result.
func (w *Workspace) manualEditTask(ctx context.Context, task string, edit app.ManualTaskEdit) (string, error) {
	if isAutomaticProposalContext(ctx) {
		return "", app.ErrManualStageRequiresOwner
	}
	m, service, current, provider, err := w.marshalActive(ctx)
	if err != nil {
		return "", err
	}
	runID, taskID := w.manualTaskTarget(ctx, current, task)
	// A chat proposal owns its own saved receipt. Handle typed commands here.
	typed := !app.IsMarshalChatOrder(ctx)
	if typed {
		if saved, ok := w.saveTypedOwnerEdit(ctx, runID+"/"+taskID, edit, ""); ok {
			return saved, nil
		}
	}
	ctx, err = w.manualOwner(ctx)
	if err != nil {
		return "", err
	}
	reply, err := w.runtime.ManualEditTask(ctx, service, runID, taskID, edit)
	if _, step := app.ManualRunBusyStep(err); typed && step != "" {
		if saved, ok := w.saveTypedOwnerEdit(context.WithoutCancel(ctx), runID+"/"+taskID, edit, step); ok {
			return saved, nil
		}
	}
	if err != nil {
		return "", manualPlainError(err)
	}
	if run, readErr := service.Snapshot(context.WithoutCancel(ctx), runID); readErr == nil && runID == current {
		w.marshalPublish(m, runID, newMarshalPanel(runID, provider, run, "task "+taskID+" changed by you"))
	}
	w.recordActivityFrom(ctx, reply)
	if edit.Check != "" {
		go w.announceOwnerCheck(context.WithoutCancel(ctx), m, service, runID, taskID, current, provider)
	}
	return reply, nil
}

// announceOwnerCheck waits, off the command, until the check the owner just
// set has an outcome on the task's result, then shows it on the Board and in
// Activity. It gives up once the check's own bound has passed.
func (w *Workspace) announceOwnerCheck(ctx context.Context, m *marshalSession, service *app.MarshalService, runID, taskID, current, provider string) {
	for deadline := time.Now().Add(11 * time.Minute); time.Now().Before(deadline); time.Sleep(500 * time.Millisecond) {
		run, err := service.Snapshot(ctx, runID)
		if err != nil {
			return
		}
		for _, t := range run.Tasks {
			if t.PlanTaskID != taskID {
				continue
			}
			switch t.OwnerCheckOutcome() {
			case "":
				return
			case marshal.OwnerCheckRunning:
				continue
			}
			if runID == current {
				w.marshalPublish(m, runID, newMarshalPanel(runID, provider, run, "task "+taskID+": "+t.OwnerCheckText()))
			}
			w.RecordActivity(taskID + ": " + t.OwnerCheckText())
			return
		}
	}
}

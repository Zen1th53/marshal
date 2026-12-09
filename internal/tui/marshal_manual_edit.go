package tui

import (
	"context"
	"errors"
	"strings"

	"github.com/Zen1th53/marshal/internal/app"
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
		return w.manualEditTask(ctx, args[0], app.ManualTaskEdit{Check: strings.Join(args[2:], " ")})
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
	ctx, err = w.manualOwner(ctx)
	if err != nil {
		return "", err
	}
	reply, err := w.runtime.ManualEditTask(ctx, service, runID, taskID, edit)
	if err != nil {
		return "", manualPlainError(err)
	}
	if run, readErr := service.Snapshot(context.WithoutCancel(ctx), runID); readErr == nil && runID == current {
		w.marshalPublish(m, runID, newMarshalPanel(runID, provider, run, "task "+taskID+" changed by you"))
	}
	w.RecordActivity(reply)
	return reply, nil
}

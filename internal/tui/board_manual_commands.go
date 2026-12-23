package tui

import (
	"context"
	"encoding/json"
	"errors"
	"strings"

	"github.com/Zen1th53/marshal/internal/app"
	"github.com/Zen1th53/marshal/internal/store"
)

func deferrableBoardStage(stage string) bool {
	return manualBuildStage(stage) || stage == "merge" || stage == "review" || stage == "retry"
}

func boardManualCommand(line string) bool {
	fields := strings.Fields(line)
	return len(fields) >= 3 && strings.EqualFold(fields[0], "/marshal") && deferrableBoardStage(strings.ToLower(fields[1]))
}

// saveWaitingWebCommand can acknowledge a held typed command only after it
// is on disk. The normal command path also checks for a review starting
// after this browser admission.
func (w *Workspace) saveWaitingWebCommand(ctx context.Context, line string) (string, error) {
	fields := strings.Fields(line)
	stage := strings.ToLower(fields[1])
	var task string
	var fresh bool
	var err error
	if stage == "retry" {
		task, fresh, err = marshalRetryArguments(fields[2:])
	} else {
		stage, task, err = manualStageArguments(stage, fields[2:])
	}
	if err != nil {
		return "", err
	}
	run, task, err := w.manualCommandTarget(ctx, task)
	if err != nil {
		return "", err
	}
	return w.saveBoardCommand(ctx, run, task, stage, fresh, nil)
}

type savedBoardCommand struct {
	Source       string
	FreshSession bool
	TaskDigest   string `json:",omitempty"`
}

func isBoardOrder(o store.DeferredOwnerOrder) bool {
	return strings.HasPrefix(o.Kind, "board/")
}

func boardOrderLabel(o store.DeferredOwnerOrder) string {
	stage := strings.TrimPrefix(o.Kind, "board/")
	switch stage {
	case "build.skip-tests":
		return "build " + o.TaskID + " --skip-tests"
	case "build.from-scratch":
		return "build " + o.TaskID + " --from-scratch"
	}
	return stage + " " + o.TaskID
}

func boardOrderWait(o store.DeferredOwnerOrder) string {
	return boardOrderLabel(o) + " waits for " + boardOrderStep(o) + "."
}

// boardCommandSaved ends the answer of every command that was saved and not run.
const boardCommandSaved = "Command saved."

// boardOrderStep is what a saved command waits for, in words.
func boardOrderStep(o store.DeferredOwnerOrder) string {
	if o.Command == "" || o.Command == "review" {
		return "the review of " + o.TaskID
	}
	return app.ManualLongStepWords(o.Command)
}

// saveBoardCommand holds a typed command only for the review of its own
// target, or behind a command already saved for that target, and a merge also
// for the merge, check or close of its run that runs now. The runtime's
// reviewed-task check is repeated under the writer, so a review starting
// between this read and execution is saved as well.
func (w *Workspace) saveBoardCommand(ctx context.Context, run, task, stage string, fresh bool, cause error) (string, error) {
	if !w.ownsDeferredOrders() || !deferrableBoardStage(stage) || task == "" ||
		app.DeferredOwnerApply(ctx) || app.IsMarshalChatOrder(ctx) || isAutomaticProposalContext(ctx) {
		return "", cause
	}
	var review *app.ManualReviewWait
	_, step := app.ManualRunBusyStep(cause)
	if stage != "merge" {
		step = ""
	}
	if cause != nil && step == "" && !errors.As(cause, &review) {
		return "", cause
	}
	waits := step
	if review == nil && step == "" {
		bare := w.runtime.Marshal()
		if bare == nil {
			return "", nil
		}
		if !bare.ReviewingManualTask(run, task) {
			orders, err := w.store.WaitingBoardOrders(ctx, w.projectID, run, task)
			if err != nil {
				return "", plainSentence("Could not check saved Board commands: "+err.Error(), err)
			}
			if len(orders) == 0 {
				return "", nil
			}
			waits = orders[len(orders)-1].Command
		}
	}
	if _, err := w.manualOwner(ctx); err != nil {
		return "", err
	}
	if manual, err := w.manualMode(ctx); err != nil || !manual {
		if err != nil {
			return "", err
		}
		return "", app.ErrManualStageRequiresOwner
	}
	digest := app.ManualReviewTarget(ctx)
	if step != "" {
		// The merge is for the hand-in the owner saw when he gave it.
		digest = app.ManualTaskTarget(ctx)
	}
	if (stage == "review" || step != "") && digest == "" {
		record, err := w.store.GetMarshalRun(ctx, w.runtime.ProjectID(), run)
		if err != nil {
			return "", err
		}
		i := manualTaskIndex(record.Value, task)
		if i < 0 {
			return "", errors.New("the task is no longer in the run")
		}
		digest = app.TaskCommandDigest(record.Value.Tasks[i])
	}
	payload, err := json.Marshal(savedBoardCommand{Source: sourceOfContext(ctx), FreshSession: fresh, TaskDigest: digest})
	if err != nil {
		return "", err
	}
	o := store.DeferredOwnerOrder{RunID: run, TaskID: task, Kind: "board/" + stage, Command: firstSet(waits, "review"), Payload: string(payload)}
	if _, err = w.store.QueueDeferredOwnerOrder(ctx, w.projectID, o); err != nil {
		return "", plainSentence("Could not save "+boardOrderLabel(o)+": "+err.Error(), err)
	}
	line := boardOrderWait(o)
	w.recordActivityFrom(ctx, line)
	w.requestRepaint()
	w.kickDeferredOrders(run, task)
	return line + " " + boardCommandSaved, nil
}

func (w *Workspace) deferredBoardApply(o store.DeferredOwnerOrder) (func(context.Context) (string, error), string, error) {
	var p savedBoardCommand
	if err := json.Unmarshal([]byte(o.Payload), &p); err != nil {
		return nil, commandSourceBoard, err
	}
	stage := strings.TrimPrefix(o.Kind, "board/")
	if !deferrableBoardStage(stage) || o.TaskID == "" || o.RunID == "" {
		return nil, p.Source, errors.New("invalid saved Board command")
	}
	return func(ctx context.Context) (string, error) {
		if stage == "retry" {
			args := []string{o.RunID + "/" + o.TaskID}
			if p.FreshSession {
				args = append(args, "fresh-session")
			}
			return w.marshalRetry(ctx, args)
		}
		record, err := w.store.GetMarshalRun(ctx, w.runtime.ProjectID(), o.RunID)
		if err != nil {
			return "", err
		}
		if stage == "review" {
			ctx = app.WithManualReviewTarget(ctx, p.TaskDigest)
		} else if p.TaskDigest != "" {
			ctx = app.WithManualTaskTarget(ctx, p.TaskDigest)
		}
		return w.runManualStageRetrying(ctx, o.RunID, record.Revision, stage, o.TaskID)
	}, p.Source, nil
}

func (w *Workspace) boardCommandWaits() []string {
	if w.store == nil || w.projectID == "" {
		return nil
	}
	orders, err := w.store.WaitingBoardOrders(w.workers.context(), w.projectID, "", "")
	if err != nil {
		return nil // the owner gets an explicit error if a save fails
	}
	lines := make([]string, 0, len(orders))
	for _, o := range orders {
		lines = append(lines, cleanBoard(w.redactedLabel(boardOrderWait(o))))
	}
	return lines
}

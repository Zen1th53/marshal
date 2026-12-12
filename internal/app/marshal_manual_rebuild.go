package app

import (
	"context"
	"errors"
	"fmt"

	"github.com/Zen1th53/marshal/internal/events"
	"github.com/Zen1th53/marshal/internal/marshal"
	"github.com/Zen1th53/marshal/internal/marshal/driver"
	"github.com/Zen1th53/marshal/internal/model"
	"github.com/Zen1th53/marshal/internal/worktree"
)

type manualRebuildKey struct{}

type manualRebuildOrder struct{ fromScratch bool }

func ownerRebuildWorkspace(ctx context.Context, task marshal.Task) bool {
	order, ok := ctx.Value(manualRebuildKey{}).(manualRebuildOrder)
	if task.InterruptedRetry != 0 && !task.OwnerRebuildPending && !order.fromScratch {
		return false
	}
	return order.fromScratch || (ok || task.OwnerRebuildPending || task.RebuildSeed != nil) &&
		(task.ResultCommit != "" || task.FailedAttemptCommit != "" || task.RebuildSeed != nil && task.KeptWork == "")
}

// Older owner returns recorded the owner in the decision stream. A later
// dispatch consumes that order, even if the task is subsequently returned.
func (s *MarshalService) restoreOwnerRebuild(ctx context.Context, runID string, task *marshal.Task) error {
	if ownerRebuildWorkspace(ctx, *task) || task.ResultCommit == "" && task.FailedAttemptCommit == "" {
		return nil
	}
	history, err := s.Store.MarshalDecisions(ctx, runID)
	if err != nil {
		return err
	}
	for i := len(history) - 1; i >= 0; i-- {
		event := history[i]
		if event.TaskID != task.PlanTaskID {
			continue
		}
		switch event.Type {
		case events.EventTypeMarshalTaskDispatched:
			return nil
		case events.EventTypeMarshalTaskReturned, events.EventTypeMarshalTaskReassigned, events.EventTypeMarshalEscalated:
			if _, referenced := event.Data["event_artifact"]; referenced {
				event, err = s.fullMarshalEvent(event)
				if err != nil {
					return err
				}
			}
			by, _ := event.Data["returned_by"].(string)
			if by != "" || event.Data["actor"] == "operator" && event.Data["self_approved"] != true {
				task.OwnerRebuildPending = true
				return nil
			}
		}
	}
	return nil
}

// A conflict return can already name the new integration head in Task.BaseCommit.
// The immutable hand-in still names the base on which its result was made.
func (s *MarshalService) manualRebuildReplay(ctx context.Context, runID string, task marshal.Task, onto string) (*worktree.Replay, error) {
	order, _ := ctx.Value(manualRebuildKey{}).(manualRebuildOrder)
	if order.fromScratch {
		return nil, nil
	}
	if task.QuarantinedRef != "" {
		return nil, fmt.Errorf("cannot rebuild %s from quarantined work", task.PlanTaskID)
	}
	base, result := task.BaseCommit, task.ResultCommit
	if result == "" && task.RebuildSeed != nil {
		base, result = task.RebuildSeed.BaseCommit, task.RebuildSeed.ResultCommit
	}
	if result == "" {
		result = task.FailedAttemptCommit
	}
	if result != "" && result == task.ResultCommit {
		for attempt := MarshalReviewAttempt(task) - 1; attempt > 0; attempt-- {
			handIn, err := s.Store.GetMarshalHandIn(ctx, runID, task.PlanTaskID, attempt)
			if errors.Is(err, model.ErrNotFound) {
				continue
			}
			if err != nil {
				return nil, err
			}
			if handIn.Value.ResultCommit == result {
				base = handIn.Value.BaseCommit
				break
			}
		}
	}
	if !marshalCommitPattern.MatchString(base) || !marshalCommitPattern.MatchString(result) ||
		!gitIsAncestor(ctx, s.Repository, base, result) {
		return nil, fmt.Errorf("cannot rebuild %s: the prior work's original base could not be verified", task.PlanTaskID)
	}
	if err := pinPriorResult(ctx, s.Repository, runID, task.PlanTaskID, result); err != nil {
		return nil, err
	}
	return &worktree.Replay{Base: base, Result: result, Onto: onto}, nil
}

// A governed runner can read the run between journaled launch and completion.
func rebuildLaunchRun(run marshal.Run, req driver.Request) marshal.Run {
	if op := run.Operation; op != nil && op.Kind == "launch" && op.TaskID == req.Task.PlanTaskID &&
		op.Dir == req.Worktree && op.LaunchBase != nil && op.LaunchBase.RebuildWorkspace &&
		op.LaunchBase.ProcessStarted && op.Next != nil {
		return *op.Next
	}
	return run
}

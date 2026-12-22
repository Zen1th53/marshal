package app

import (
	"context"

	"github.com/Zen1th53/marshal/internal/execution"
	"github.com/Zen1th53/marshal/internal/marshal"
)

// settleFailedManualBuild frees a task whose Manual build ended without a
// hand-in, so the owner can build it again or drop it. The attempt itself
// stays a failure. A task that already moved on, that waits for an approval
// or a pause, or whose worker is not proven to have ended is left alone.
func (s *MarshalService) settleFailedManualBuild(ctx context.Context, a marshal.ManualAttempt) error {
	run, rev, err := s.load(ctx, a.RunID)
	if err != nil {
		return err
	}
	if !s.failedBuildLeftDispatched(ctx, a.RunID, run, a.TaskID) {
		return nil
	}
	run, _, err = s.reconcileWorkerSlots(ctx, a.RunID, run, rev, false)
	if err != nil {
		return err
	}
	t := run.Tasks[taskIndex(run, a.TaskID)]
	if j := run.SlotIndex(t.LaunchKey); j >= 0 && run.Slots[j].Active() {
		return nil
	}
	if err := s.requeueEndedProcess05Tasks(ctx, run, a.TaskID, true); err != nil {
		return err
	}
	return s.settleManualAttemptAs(ctx, a, false, marshal.ManualSafeguardsOptional, nil)
}

// failedBuildLeftDispatched reports whether the task still says it is being
// built although nothing builds it and no pending answer would continue it.
func (s *MarshalService) failedBuildLeftDispatched(ctx context.Context, runID string, run marshal.Run, taskID string) bool {
	i := taskIndex(run, taskID)
	return i >= 0 && run.Settings.EffectiveWorkMode() == marshal.WorkModeManual &&
		run.Tasks[i].State == marshal.Dispatched && !run.Tasks[i].StaleProcessExitUnverified &&
		run.Operation == nil && run.Pause == nil && run.CommandFence == "" &&
		!s.dispatchLive(runID, taskID) && !s.requeueGovernedApprovalTask(ctx, run, run.Tasks[i])
}

// requeueEndedProcess05Tasks makes the run's failed execution tasks available
// again in the governed edition, where a failed task otherwise ends the whole
// execution, its sibling tasks included. The selected task is also freed when
// it completed and completed says its result is not kept.
func (s *MarshalService) requeueEndedProcess05Tasks(ctx context.Context, run marshal.Run, selected string, completed bool) error {
	if marshal.ManualSafeguardsOptional || s.runtime == nil || run.Settings.EffectiveWorkMode() != marshal.WorkModeManual {
		return nil
	}
	parts, err := s.runtime.process05Runs(ctx, run)
	if err != nil || len(parts) == 0 {
		return err
	}
	engine := s.runtime.Execution().Engine()
	for id, task := range parts[0].Tasks {
		if id != selected && task.State != execution.TaskFailed {
			continue
		}
		if err := engine.RequeueEndedManualTask(ctx, parts[0].RunID, id, completed && id == selected); err != nil {
			return err
		}
	}
	return nil
}

// freeStrandedManualBuild settles a task an earlier build left dispatched: an
// older version did not, or saving the settlement failed. It reports whether
// the run changed.
func (s *MarshalService) freeStrandedManualBuild(ctx context.Context, runID string, run marshal.Run, taskID string) (bool, error) {
	if !s.failedBuildLeftDispatched(ctx, runID, run, taskID) {
		return false, nil
	}
	attempts, err := s.Store.ManualAttempts(ctx, s.ProjectID, runID)
	if err != nil {
		return false, err
	}
	for _, a := range attempts { // newest first
		if a.Stage != "build" || a.TaskID != taskID {
			continue
		}
		if a.Finished.IsZero() {
			return false, nil
		}
		return true, s.settleFailedManualBuild(ctx, a)
	}
	return false, nil
}

// freeStrandedManualBuilds does so for every run when the project opens. A
// task it cannot free is reported by the next order on it.
func (s *MarshalService) freeStrandedManualBuilds(ctx context.Context) {
	runs, err := s.Store.MarshalRuns(ctx, s.ProjectID)
	if err != nil {
		return
	}
	for id, record := range runs {
		for _, t := range record.Value.Tasks {
			if t.State != marshal.Dispatched {
				continue
			}
			run, _, err := s.load(ctx, id)
			if err != nil {
				break
			}
			_, _ = s.freeStrandedManualBuild(ctx, id, run, t.PlanTaskID)
		}
	}
}

// DropNeedsAmendedPlan refuses to drop a task where the approved plan decides
// which tasks exist, and names the order that changes it.
const DropNeedsAmendedPlan = "dropping a task needs an amended plan in this edition: /marshal amend <which task to remove and why>"

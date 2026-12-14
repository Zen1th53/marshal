//go:build !governed

package execution

import (
	"context"
	"fmt"
	"slices"

	"github.com/Zen1th53/marshal/internal/plan"
)

// AdvanceTaskLaneBase lets the next attempt of a returned lane-parent task
// open from base, a descendant of the base its previous attempt ran on. The
// previous attempt keeps its lane, worktree and evidence; only its binding is
// recorded as superseded, so OpenTaskLaneRework admits exactly this base for
// the next attempt. It never runs a worker and grants nothing.
//
// The previous attempt must carry the task's own approved binding over its
// base and no longer run, and base must descend from both that base and the
// parent's approved base: an attempt can move forward along the run's
// integration history, never sideways or back.
func (e *Engine) AdvanceTaskLaneBase(ctx context.Context, parentID, taskID, base string) error {
	if !requiredCompletionObject(base) {
		return fmt.Errorf("%w: invalid task lane base", ErrRunInvalid)
	}
	e.operationMu.Lock()
	defer e.operationMu.Unlock()
	e.laneCommitMu.Lock()
	defer e.laneCommitMu.Unlock()
	parent, err := e.store.GetRun(ctx, parentID)
	if err != nil {
		return err
	}
	reopen := parent.State == RunDonePendingVerification
	if parent.ParentRunID != "" || parent.Mode != plan.ModeUltra || parent.Delivery != DeliveryPreserveBranch || parent.BaseCommit == "" || (parent.State.IsTerminal() && !reopen) || parent.State == RunPaused || parent.State == RunCancelling {
		return fmt.Errorf("%w: invalid task lane parent", ErrRunInvalid)
	}
	if _, active := e.activeRuns[parentID]; active {
		return fmt.Errorf("%w: whole parent is already executing", ErrInvalidStateTransition)
	}
	task, ok := parent.Tasks[taskID]
	if err := validateTaskLaneOrigin(task, ok, parentID, taskID, base); err != nil {
		return err
	}
	current := parent.TaskLanes[taskID]
	if current == "" {
		return fmt.Errorf("%w: task lane base advance has no previous attempt", ErrRunConflict)
	}
	lane, err := e.store.GetRun(ctx, current)
	if err != nil {
		return err
	}
	if lane.BaseCommit == base {
		return nil
	}
	if _, active := e.activeRuns[current]; active || lane.State == RunRunning || lane.State == RunNeedsApproval || lane.State == RunCancelling {
		return fmt.Errorf("%w: task lane %s is still %s", ErrRunBlocked, current, lane.State)
	}
	if lane.BaseCommit == "" {
		return fmt.Errorf("%w: previous task lane base_commit: expected a commit, found an empty value", ErrRunConflict)
	}
	// A verified model switch has already retired the old task binding.
	// As in openTaskLane, match its exact recorded predecessor, and still
	// require ancestry from both the parent and the previous attempt.
	switched := slices.Contains(parent.TaskProviderSwitches[taskID].PriorBindings, lane.ParentBinding)
	if lane.ParentRunID != parentID || lane.LaneTaskID != taskID || !switched && lane.ParentBinding != taskLaneBinding(parent, task, lane.BaseCommit) {
		return taskLaneIdentityMismatch(lane, parentID, taskID, lane.BaseCommit, taskLaneBinding(parent, task, lane.BaseCommit))
	}
	root := parent.Provenance.RepoRoot
	for _, from := range []string{parent.BaseCommit, lane.BaseCommit} {
		if err := requiredCompletionAncestry(ctx, root, from, base); err != nil {
			return fmt.Errorf("%w: task lane base_commit: expected a descendant of %s, found %s", ErrRunConflict, from, base)
		}
	}
	record := parent.TaskLaneBaseAdvances[taskID]
	if !slices.Contains(record.PriorBindings, lane.ParentBinding) {
		record.PriorBindings = append(record.PriorBindings, lane.ParentBinding)
	}
	record.Base = base
	if _, err = e.journal.Append(JournalEvent{RunID: parentID, TaskID: taskID, Actor: "MARSHAL_ENGINE", EventType: "TASK_LANE_BASE_ADVANCED", Summary: fmt.Sprintf("next attempt from %s (previous attempt base %s)", base, lane.BaseCommit)}); err != nil {
		return err
	}
	if parent.TaskLaneBaseAdvances == nil {
		parent.TaskLaneBaseAdvances = map[string]LaneBaseAdvance{}
	}
	parent.TaskLaneBaseAdvances[taskID] = record
	return e.persistLaneSnapshotLocked(ctx, &parent)
}

// laneBaseAdvanced reports whether lane is a previous attempt that
// AdvanceTaskLaneBase superseded for an attempt from base.
func laneBaseAdvanced(parent ExecutionRun, taskID string, lane ExecutionRun, base string) bool {
	record, ok := parent.TaskLaneBaseAdvances[taskID]
	return ok && record.Base == base && slices.Contains(record.PriorBindings, lane.ParentBinding)
}

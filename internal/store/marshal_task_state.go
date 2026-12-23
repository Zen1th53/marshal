package store

import (
	"encoding/json"
	"fmt"

	"github.com/Zen1th53/marshal/internal/marshal"
)

// Snapshot validation runs under the same transaction as revision checks.
// Initial snapshots retain persisted states, so importing saved runs never
// requires replaying historical work through the lifecycle.
func checkTaskSnapshotWrite[T any](previous []byte, value T) error {
	return checkTaskSnapshotWriteForPlan(previous, value, false)
}

func checkTaskSnapshotWriteForPlan[T any](previous []byte, value T, rebind bool) error {
	switch next := any(value).(type) {
	case marshal.Task:
		var old marshal.Task
		if err := json.Unmarshal(previous, &old); err != nil {
			return err
		}
		return marshal.SetTaskState(&old, next.State)
	case marshal.Run:
		var old marshal.Run
		if err := json.Unmarshal(previous, &old); err != nil {
			return err
		}
		amended := next.PlanVersion > old.PlanVersion || rebind && old.State == marshal.AwaitingUser && old.PlanID != next.PlanID
		byID := map[string]marshal.Task{}
		for _, task := range old.Tasks {
			byID[task.PlanTaskID] = task
		}
		for _, task := range next.Tasks {
			prior, exists := byID[task.PlanTaskID]
			if !exists {
				continue
			}
			ownerDrop := task.OwnerDropped && task.State == marshal.Cancelled && marshal.OwnerDropAllowed(old, prior)
			if task.OwnerDropped && !prior.OwnerDropped && !ownerDrop {
				return fmt.Errorf("cannot save task %s: invalid owner drop", task.PlanTaskID)
			}
			// Only a newer plan replacing this task's definition and artifact may
			// reopen terminal work. A run-wide revision alone is insufficient.
			replacement := amended && task.State == marshal.Queued && marshal.TaskAmendmentReplacesArtifact(prior, task)
			if (prior.State == marshal.Merged || prior.State == marshal.Cancelled) && task.State != prior.State && !replacement {
				return fmt.Errorf("cannot save task %s: terminal work is final", task.PlanTaskID)
			}
			if amended && task.State == marshal.Queued {
				reset := task
				if err := marshal.ResetTaskForAmendment(&reset, prior); err != nil {
					return err
				}
			} else if ownerDrop || marshal.ManualDropAllowed(next, prior.State, task.State) || recordingRetryCompleted(old, prior, task) || ownerCheckedMergeCompleted(old, prior, task) || mergeAcceptanceUndone(old, next, prior, task) {
				continue
			} else if err := marshal.SetTaskState(&prior, task.State); err != nil {
				return err
			}
		}
	default:
		return fmt.Errorf("cannot save task state: unsupported snapshot type %T", value)
	}
	return nil
}

// A verified recording retry completes the original dispatch directly from
// its recording pause. The staged receipt binds the result to that task.
func recordingRetryCompleted(old marshal.Run, prior, next marshal.Task) bool {
	op, pause := old.Operation, old.Pause
	return marshal.ManualSafeguardsOptional && old.Settings.EffectiveWorkMode() == marshal.WorkModeManual && !old.Process05Bound &&
		old.State == marshal.AwaitingUser && old.CommandFence == "" && pause != nil && pause.Code == marshal.CodeHandInNotRecorded &&
		pause.Action == marshal.PauseRetryTask && prior.State == marshal.Escalated && prior.Mode == marshal.Native &&
		prior.EscalationCode == marshal.CodeHandInNotRecorded && next.State == marshal.HandedIn &&
		op != nil && op.Kind == "hand-in" && op.TaskID == prior.PlanTaskID && op.Event.Data["recording_retry"] == true &&
		op.Next != nil && op.HandIn != nil && op.HandIn.ResultCommit != "" && op.HandIn.ResultCommit == next.ResultCommit &&
		op.HandIn.BaseCommit == prior.BaseCommit && op.HandIn.Worker == prior.Worker && op.HandIn.Mode == prior.Mode &&
		next.BaseCommit == prior.BaseCommit && next.Branch == prior.Branch && next.Worker == prior.Worker && next.Mode == prior.Mode
}

// The owner's merge intent is persisted before publishing. Only completion of
// that exact intent can move a checked hand-in directly to Merged.
func ownerCheckedMergeCompleted(old marshal.Run, prior, next marshal.Task) bool {
	op := old.Operation
	return op != nil && op.Kind == "merge" && op.TaskID == prior.PlanTaskID && op.Next != nil &&
		op.Merge.MatchesOwnerCheckedResult(old, prior) && next.State == marshal.Merged && next.ResultCommit == prior.ResultCommit
}

// A merge that ended before it moved anything gives back the hand-in that only
// its own order had accepted, in the save that closes its journal.
func mergeAcceptanceUndone(old, next marshal.Run, prior, task marshal.Task) bool {
	op := old.Operation
	return op != nil && op.Kind == "merge" && op.TaskID == prior.PlanTaskID && next.Operation == nil &&
		task.State == marshal.HandedIn && task.ResultCommit == prior.ResultCommit && op.Merge.UndoMergeAcceptance(&prior)
}

package app

import (
	"context"
	"fmt"
	"path/filepath"
	"slices"
	"strings"

	"github.com/Zen1th53/marshal/internal/events"
	"github.com/Zen1th53/marshal/internal/marshal"
)

// manualTaskAlive reports whether a task of a default-edition Manual run
// still has a worker editing its files. Only such a task holds back the
// merge of another task with overlapping files: a hand-in, an accepted task
// or a returned, queued or dropped one is the owner's to order as he wants,
// and a later merge of it is revalidated against the work merged before it
// (mergeBaseStale), so nothing is lost by merging in another order.
func manualTaskAlive(t marshal.Task) bool {
	return t.State == marshal.Dispatched
}

// dropManualTask ends one task of a default-edition Manual run on the
// owner's order, from any state but merged. The run is not paused: a
// dropped task neither blocks another task's merge nor the delivery. Its
// branch and worktree are kept so the work stays recoverable, and the reply
// names them. Tasks that depended on it no longer wait for it.
func (s *MarshalService) dropManualTask(ctx context.Context, runID string, run marshal.Run, rev int64, taskID, actor string, chat bool) (string, error) {
	i := taskIndex(run, taskID)
	if i < 0 {
		return "", fmt.Errorf("there is no task %q in this run", taskID)
	}
	t := &run.Tasks[i]
	switch t.State {
	case marshal.Merged:
		return "", fmt.Errorf("task %s is already merged into the run, so it cannot be dropped", taskID)
	case marshal.Cancelled:
		return taskID + " was already dropped.", nil
	}
	if s.dispatchLive(runID, taskID) {
		return "", fmt.Errorf("a worker is building %s now: stop it first (Shift+X on the Board, or /marshal stop), then drop it", taskID)
	}
	was := t.State
	// The owner's order ends the task from any state; the lifecycle table
	// only lets escalated tasks be cancelled because Auto needs a reviewed
	// plan amendment, which Manual does not.
	if err := marshal.DropTask(run, t); err != nil {
		return "", err
	}
	t.EscalationReason, t.EscalationCode = "", ""
	var freed []string
	for _, other := range run.Tasks {
		if other.State != marshal.Merged && other.State != marshal.Cancelled && slices.Contains(other.DependsOn, taskID) {
			freed = append(freed, other.PlanTaskID)
		}
	}
	if run.CloseAuthorization != nil {
		run.CloseAuthorization.Voided = true
	}
	if run.Pause != nil && (run.Pause.TaskID == taskID || run.Pause.Code == marshal.CodeTaskCancelled) {
		resume := run.Pause.ResumeState
		if resume == "" || resume == marshal.AwaitingUser {
			resume = marshal.Merging
		}
		run.State, run.Pause = resume, nil
	}
	open, merged := 0, 0
	for _, other := range run.Tasks {
		switch other.State {
		case marshal.Merged:
			merged++
		case marshal.Cancelled:
		default:
			open++
		}
	}
	next := ""
	switch {
	case open == 0 && merged > 0 && run.State != marshal.AwaitingUser:
		run.State = marshal.Verifying
		next = " Every other task is merged: deliver the run to your branch with /marshal close (or ask the Marshal to close it)."
	case open == 0 && merged == 0:
		run.State, run.Pause = marshal.Closed, nil
		run.DeliveryKind = DeliveryNotDelivered
		next = " No task is left in this run, so it is closed without delivering; your branch is unchanged."
	}
	data := map[string]any{"reason": "dropped by the owner", "actor": actor, "from_state": string(was)}
	if chat {
		data["via"] = MarshalChatOrderVia
	}
	if t.Branch != "" {
		data["branch"] = t.Branch
	}
	event, err := s.decisionEvent(runID, taskID, events.EventTypeMarshalTaskCancelled, data)
	if err != nil {
		return "", err
	}
	if err := s.saveMarshalState(ctx, runID, run, rev, &event, nil, 0); err != nil {
		return "", err
	}
	s.forgetLaneAdmissionRetry(runID, taskID)
	// Tasks that waited for it no longer do: their contract changes with the
	// plan, as an owner's edit, so their launch still matches the plan.
	for _, id := range freed {
		if _, err := s.applyOwnerTaskEdit(ctx, runID, id, ManualTaskEdit{RemoveDependsOn: []string{taskID}}, actor); err != nil {
			return "", fmt.Errorf("%s is dropped, but %s still waits for it: %w", taskID, id, err)
		}
	}
	reply := fmt.Sprintf("%s is dropped (it was %s). It no longer blocks other tasks' merges or the delivery.", taskID, manualStateWords(was))
	if where := s.manualDroppedWorkWhere(*t, runID); where != "" {
		reply += " " + where
	}
	if len(freed) > 0 {
		reply += " " + strings.Join(freed, ", ") + " no longer wait for it."
	}
	return reply + next, nil
}

// manualDroppedWorkWhere names where a dropped task's work is kept.
func (s *MarshalService) manualDroppedWorkWhere(t marshal.Task, runID string) string {
	if t.ResultCommit == "" && t.FailedAttemptCommit == "" {
		return ""
	}
	where := "Its work is kept on the branch " + t.Branch
	if s.Worktrees != "" {
		where += " (worktree " + filepath.Join(s.Worktrees, taskArtifactID(runID, t)) + ")"
	}
	return where + "."
}

func manualStateWords(state marshal.TaskState) string {
	switch state {
	case marshal.Queued:
		return "not built yet"
	case marshal.HandedIn:
		return "handed in"
	case marshal.Returned, marshal.Reassigned:
		return "sent back for rework"
	case "":
		return "new"
	}
	return string(state)
}

// manualNothingBuilt reports a run with tasks of which none was ever built
// or merged: every task is queued or dropped, with no hand-in.
func manualNothingBuilt(run marshal.Run) bool {
	open := 0
	for _, t := range run.Tasks {
		switch {
		case t.State == marshal.Cancelled:
		case t.State == marshal.Queued && t.ResultCommit == "" && t.FailedAttemptCommit == "":
			open++
		default:
			return false
		}
	}
	return open > 0
}

// closeUnbuiltManualRun closes a default-edition Manual run in which nothing
// was built: the owner's close drops every queued task, the last drop closes
// the run without a delivery, and the branch is unchanged.
func (s *MarshalService) closeUnbuiltManualRun(ctx context.Context, runID string, run marshal.Run, rev int64, actor string) (string, error) {
	var dropped []string
	for {
		next := ""
		for _, t := range run.Tasks {
			if t.State != marshal.Cancelled {
				next = t.PlanTaskID
				break
			}
		}
		if next == "" {
			break
		}
		if _, err := s.dropManualTask(ctx, runID, run, rev, next, actor, isMarshalChatOrder(ctx)); err != nil {
			return "", err
		}
		dropped = append(dropped, next)
		var err error
		if run, rev, err = s.load(ctx, runID); err != nil {
			return "", err
		}
	}
	return fmt.Sprintf("Nothing was built in this run, so it is closed without delivering; your branch is unchanged. Dropped: %s.", strings.Join(dropped, ", ")), nil
}

// dropReplacedManualTasks makes a new task list replace the old one: every
// task of the run that was never built and is not in the new list is
// dropped the way the owner's drop does it (its dependents are freed), so
// the run holds one list with no stale or duplicated tasks. Built, handed
// in and merged tasks stay. The caller holds the run's writer lock.
func (s *MarshalService) dropReplacedManualTasks(ctx context.Context, runID string, draft MarshalDraft) (marshal.Run, error) {
	actor := "owner"
	if s.runtime != nil {
		if a, err := s.runtime.requireManualPlanningOwner(ctx); err == nil && a != "" {
			actor = a
		}
	}
	keep := map[string]bool{}
	for _, t := range draft.Tasks {
		keep[t.PlanTaskID] = true
	}
	for {
		run, rev, err := s.load(ctx, runID)
		if err != nil {
			return run, err
		}
		next := ""
		for _, t := range run.Tasks {
			if !keep[t.PlanTaskID] && t.State == marshal.Queued && t.ResultCommit == "" && t.FailedAttemptCommit == "" {
				next = t.PlanTaskID
				break
			}
		}
		if next == "" {
			return run, nil
		}
		if _, err := s.dropManualTask(ctx, runID, run, rev, next, actor, isMarshalChatOrder(ctx)); err != nil {
			return run, err
		}
	}
}

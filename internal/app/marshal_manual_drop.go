package app

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"

	"github.com/Zen1th53/marshal/internal/events"
	"github.com/Zen1th53/marshal/internal/marshal"
	"github.com/Zen1th53/marshal/internal/model"
	"github.com/Zen1th53/marshal/internal/projectknowledge"
	"github.com/Zen1th53/marshal/internal/worktree"
)

// dropOwnerTask ends one task of a default-edition run on the
// owner's order, from any state but merged. The run is not paused: a
// dropped task neither blocks another task's merge nor the delivery. Its
// branch is kept so committed work stays recoverable. Tasks that depended
// on it no longer wait for it.
func (s *MarshalService) dropOwnerTask(ctx context.Context, runID string, run marshal.Run, rev int64, taskID, actor string, chat bool) (string, error) {
	i := taskIndex(run, taskID)
	if i < 0 {
		return "", fmt.Errorf("there is no task %q in this run", taskID)
	}
	t := &run.Tasks[i]
	auto := run.Settings.EffectiveWorkMode() == marshal.WorkModeAuto
	switch t.State {
	case marshal.Merged:
		return "", fmt.Errorf("task %s is already merged into the run, so it cannot be dropped", taskID)
	case marshal.Cancelled:
		if !marshal.TaskDropped(run, *t) {
			break
		}
		if !auto {
			release, err := s.claimTask(runID, *t)
			if err != nil {
				return "", err
			}
			defer release()
			kept, err := s.removeDroppedTaskWorktree(context.WithoutCancel(ctx), runID, *t)
			if err != nil {
				return "", err
			}
			return taskID + " was already dropped." + keptFoldersNote(kept), nil
		}
		return taskID + " was already dropped.", nil
	}
	var live MarshalDispatch
	if dispatch, ok := s.liveDispatches().Load(s.marshalLiveKey(runID, taskID)); ok {
		if !auto {
			return "", manualTaskBuilding(taskID, "drop it")
		}
		live = dispatch.(MarshalDispatch)
	}
	if !auto {
		// The folder goes with the task, so nobody may work in it. In Auto it
		// stays.
		release, err := s.claimTask(runID, *t)
		if err != nil {
			return "", err
		}
		defer release()
	}
	was := t.State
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
	hasCancelledScope := auto && slices.ContainsFunc(run.Tasks, func(other marshal.Task) bool {
		return other.State == marshal.Cancelled && !marshal.TaskDropped(run, other)
	})
	if run.Pause != nil && (run.Pause.TaskID == taskID ||
		run.Pause.Code == marshal.CodeTaskCancelled && !hasCancelledScope ||
		auto && run.Pause.Code == marshal.CodeApprovalWait && t.Process05WaitApprovalID != "") {
		resume := run.Pause.ResumeState
		if resume == "" || resume == marshal.AwaitingUser {
			resume = marshal.Merging
		}
		run.State, run.Pause = resume, nil
	}
	open, merged := 0, 0
	for _, other := range run.Tasks {
		switch {
		case other.State == marshal.Merged:
			merged++
		case marshal.TaskDropped(run, other):
		default:
			open++
		}
	}
	next := ""
	switch {
	case open == 0 && merged > 0 && run.State != marshal.AwaitingUser:
		run.State = marshal.Verifying
		if !auto {
			next = " Every other task is merged: deliver the run to your branch with /marshal close (or ask the Marshal to close it)."
		}
	case open == 0 && merged == 0:
		run.State, run.Pause = marshal.Closed, nil
		run.DeliveryKind = DeliveryNotDelivered
		next = " No task is left, so the run is closed; your branch is unchanged."
	}
	data := map[string]any{"reason": "dropped by the owner", "actor": actor, "from_state": string(was)}
	if chat {
		data["via"] = MarshalChatOrderVia
	}
	if closing, _ := ctx.Value(closingRunKey{}).(bool); closing {
		// The owner closed the run: the Board reads that as cancelling the
		// run, not as dropping its last task.
		data["run_close"] = true
	}
	if t.Branch != "" {
		data["branch"] = t.Branch
	}
	event, err := s.decisionEvent(runID, taskID, events.EventTypeMarshalTaskCancelled, data)
	if err != nil {
		return "", err
	}
	// Stop the exact live attempt and release its slot only on verified exit.
	// An orphaned or unverified worker retains its reservation and worktree.
	var stopErr error
	if live.Handle != nil {
		stopErr = live.Driver.Cancel(live.Handle)
		if j := run.SlotIndex(t.LaunchKey); j >= 0 && s.LaunchSupervisor != nil {
			_, released, err := s.stageWorkerResult(run, run.Slots[j], *t, live.Handle, nil, false, event.ID)
			if err == nil {
				run.Slots[j] = released
			} else {
				run.Slots[j].State, run.Slots[j].Reason = marshal.SlotHeld, err.Error()
				stopErr = errors.Join(stopErr, err)
			}
		}
		ctx = context.WithoutCancel(ctx)
	}
	if err := s.saveMarshalState(ctx, runID, run, rev, &event, nil, 0); err != nil {
		return "", err
	}
	s.forgetLaneAdmissionRetry(runID, taskID)
	cleanupCtx := context.WithoutCancel(ctx)
	var cleanupErr error
	var keptFolders []string
	if auto {
		// Keep the checkout too so uncommitted work from an interrupted worker survives.
		writer := s.runWriter(runID)
		writer.cancelTaskReview(taskID)
		select {
		case writer.wake <- struct{}{}:
		default:
		}
		if live.Handle != nil && t.LaunchKey != "" && s.LaunchSupervisor != nil {
			cleanupErr = s.ackWorkerSlot(cleanupCtx, runID, t.LaunchKey)
		}
		if err := errors.Join(stopErr, cleanupErr); err != nil {
			return "", fmt.Errorf("%s is dropped, but worker cleanup needs attention: %w", taskID, err)
		}
	} else {
		keptFolders, cleanupErr = s.removeDroppedTaskWorktree(cleanupCtx, runID, *t)
	}

	// Tasks that waited for it no longer do: their contract changes with the
	// plan, as an owner's edit, so their launch still matches the plan.
	if !auto {
		for _, id := range freed {
			if _, err := s.applyOwnerTaskEdit(ctx, runID, id, ManualTaskEdit{RemoveDependsOn: []string{taskID}}, actor); err != nil {
				return "", errors.Join(fmt.Errorf("%s is dropped, but %s still waits for it: %w", taskID, id, err), cleanupErr)
			}
		}
	}
	if cleanupErr != nil {
		return "", cleanupErr
	}
	was_ := manualStateWords(was)
	if was_ != "" {
		was_ = " (it was " + was_ + ")"
	}
	reply := fmt.Sprintf("%s is dropped%s. It no longer blocks other merges.", taskID, was_)
	if len(freed) > 0 {
		reply += " " + strings.Join(freed, ", ") + " no longer wait for it."
	}
	if t.Branch != "" {
		if _, err := gitMarshal(cleanupCtx, s.Repository, "show-ref", "--verify", "--quiet", "refs/heads/"+t.Branch); err == nil {
			reply += " Its branch " + t.Branch + " is kept."
		}
	}
	return reply + keptFoldersNote(keptFolders) + next, nil
}

// keptFoldersNote names the folders of earlier builds a drop left in place.
func keptFoldersNote(kept []string) string {
	if len(kept) == 0 {
		return ""
	}
	return " Unfinished work of an earlier build is kept in " + strings.Join(kept, ", ") + "."
}

// removeDroppedTaskWorktree removes the task's folder and the folders its
// earlier, stopped builds left: each build has a branch and a folder of its own.
// A folder of an earlier build that still holds unfinished work, or that the
// owner works in, stays; kept names those.
func (s *MarshalService) removeDroppedTaskWorktree(ctx context.Context, runID string, t marshal.Task) (kept []string, err error) {
	if s.Worktrees == "" || t.Branch == "" {
		return nil, nil
	}
	wm := worktree.New(s.Repository, s.Worktrees)
	path := filepath.Join(s.Worktrees, taskArtifactID(runID, t))
	var current, earlier []model.Worktree
	if _, err := os.Lstat(path); err == nil {
		current = append(current, model.Worktree{Path: path, Branch: t.Branch})
	} else if !errors.Is(err, os.ErrNotExist) {
		return nil, fmt.Errorf("%s is dropped, but its worktree could not be inspected: %w", t.PlanTaskID, err)
	}
	checkouts, err := wm.Checkouts(ctx)
	if err != nil {
		return nil, fmt.Errorf("%s is dropped, but its worktrees could not be listed: %w", t.PlanTaskID, err)
	}
	for _, c := range checkouts {
		if c.Branch != t.Branch && marshalBranchOfTask(c.Branch, runID, t.PlanTaskID) {
			earlier = append(earlier, c)
		}
	}
	if len(current)+len(earlier) == 0 {
		return nil, nil
	}
	if t.StaleProcessExitUnverified || s.dispatchLive(runID, t.PlanTaskID) {
		return nil, fmt.Errorf("%s is dropped, but its worktree is still held because worker exit has not been verified", t.PlanTaskID)
	}
	forget := func(path string) {
		if s.runtime != nil {
			projectknowledge.RemoveWorktreeIndex(s.runtime.layout.RuntimeDir, path)
		}
	}
	for _, c := range current {
		if err := wm.RemoveFinished(ctx, c); err != nil {
			return nil, fmt.Errorf("%s is dropped, but its worktree could not be removed: %w", t.PlanTaskID, err)
		}
		forget(c.Path)
	}
	for _, c := range earlier {
		release, err := s.hostSessions().claimFolder(c.Path)
		if err != nil {
			kept = append(kept, c.Path)
			continue
		}
		err = wm.RemoveFinished(ctx, c)
		release()
		if errors.Is(err, model.ErrDirtyWorktree) {
			kept = append(kept, c.Path)
			continue
		}
		if err != nil {
			return kept, fmt.Errorf("%s is dropped, but the folder of an earlier build could not be removed: %w", t.PlanTaskID, err)
		}
		forget(c.Path)
	}
	return kept, nil
}

// marshalBranchOfTask reports whether branch is one this run gave the task,
// for any of its builds.
func marshalBranchOfTask(branch, runID, taskID string) bool {
	if branch == marshalTaskBranch(runID, taskID, 0) {
		return true
	}
	parts := strings.Split(branch, "/")
	if len(parts) != 4 {
		return false
	}
	revision, err := strconv.ParseInt(strings.TrimPrefix(parts[2], "r"), 10, 64)
	return err == nil && branch == marshalTaskBranch(runID, taskID, revision)
}

func manualStateWords(state marshal.TaskState) string {
	switch state {
	case marshal.Queued:
		return "not built yet"
	case marshal.HandedIn:
		return "handed in"
	case marshal.Returned, marshal.Reassigned:
		return "sent back for rework"
	}
	// Any other state (accepted, in review, ...) says more than the drop
	// knows happened to the task: say nothing of it.
	return ""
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

// closingRunKey marks a drop made by the owner's close of the whole run.
type closingRunKey struct{}

// closeUnbuiltManualRun closes a default-edition Manual run in which nothing
// was built: the owner's close drops every queued task, the last drop closes
// the run without a delivery, and the branch is unchanged.
func (s *MarshalService) closeUnbuiltManualRun(ctx context.Context, runID string, run marshal.Run, rev int64, actor string) (string, error) {
	if err := s.OwnerConversationIn(runID, run); err != nil {
		return "", err // before the first task is dropped
	}
	var dropped []string
	ctx = context.WithValue(ctx, closingRunKey{}, true)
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
		if _, err := s.dropOwnerTask(ctx, runID, run, rev, next, actor, IsMarshalChatOrder(ctx)); err != nil {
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

// manualTasksLeftOut names the tasks of the run that were never built and
// are not in a newly saved task list. They are kept: a list drafted for one
// request does not know the run's other tasks, so leaving a task out is not
// an order to drop it. The owner removes one with /marshal drop.
func manualTasksLeftOut(run marshal.Run, draft MarshalDraft) []string {
	keep := map[string]bool{}
	for _, t := range draft.Tasks {
		keep[t.PlanTaskID] = true
	}
	var out []string
	for _, t := range run.Tasks {
		if !keep[t.PlanTaskID] && t.State == marshal.Queued && t.ResultCommit == "" && t.FailedAttemptCommit == "" {
			out = append(out, t.PlanTaskID)
		}
	}
	return out
}

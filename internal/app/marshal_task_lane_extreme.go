//go:build !governed

package app

import (
	"context"
	"fmt"

	"github.com/Zen1th53/marshal/internal/execution"
	"github.com/Zen1th53/marshal/internal/marshal"
	"github.com/Zen1th53/marshal/internal/marshal/driver"
	"github.com/Zen1th53/marshal/internal/model"
	"github.com/Zen1th53/marshal/internal/plan"
	"github.com/Zen1th53/marshal/internal/projectid"
)

func (r *Runtime) prepareProcess05TaskLaneParent(ctx context.Context, s *MarshalService, run marshal.Run, req driver.Request, parent *execution.ExecutionRun) (*execution.ExecutionRun, error) {
	if s != nil {
		pin, err := s.admitLaunchBase(ctx, req.RunID, run, req.Task, nil)
		if err != nil {
			return nil, err
		}
		if req.Task.BaseCommit != pin.AdmittedBaseCommit {
			return nil, newStaleBaseRefusal(marshal.EffectsNone, LaunchBaseRefusalError{
				TaskID:          req.Task.PlanTaskID,
				ApprovedRef:     pin.DeliveryRef,
				ApprovedCommit:  pin.ApprovedBaseCommit,
				CurrentRef:      pin.DeliveryRef,
				CurrentCommit:   pin.DeliveryCommit,
				IntegrationRef:  pin.IntegrationRef,
				IntegrationHead: pin.IntegrationHead,
				Route:           "refresh task base before launching governed task lane",
				Reason:          fmt.Sprintf("stale_base: governed task base %s differs from admitted base %s", req.Task.BaseCommit, pin.AdmittedBaseCommit),
				NextCommands:    []string{"/marshal amend", "/marshal use-plan"},
			})
		}
		if parent != nil && parent.BaseCommit != "" && parent.BaseCommit != run.BaseCommit {
			return nil, newStaleBaseRefusal(marshal.EffectsNone, LaunchBaseRefusalError{
				TaskID:         req.Task.PlanTaskID,
				ApprovedRef:    pin.DeliveryRef,
				ApprovedCommit: pin.ApprovedBaseCommit,
				CurrentRef:     pin.DeliveryRef,
				CurrentCommit:  parent.BaseCommit,
				Route:          "review and approve a plan on the current delivery base",
				Reason:         "stale_base: execution parent base differs from approved delivery base",
				NextCommands:   []string{"/marshal amend", "/marshal use-plan"},
			})
		}
	}
	if run.Process05Bound && !run.Process05Parallel {
		return parent, nil
	}
	if !run.Process05Bound || req.Task.Mode != marshal.Governed || !marshalDepsMerged(run, req.Task) {
		return nil, fmt.Errorf("%w: task lane requires reviewed dependencies", execution.ErrRunBlocked)
	}
	if parent.State == execution.RunPaused {
		// The person paused the run: no new lane opens until they resume.
		return nil, fmt.Errorf("%w: execution run %s is paused, so no lane opened for %s", ErrProcess05Paused, parent.RunID, req.Task.PlanTaskID)
	}
	if err := r.Execution().Engine().SetTaskLaneParent(ctx, parent.RunID, run.BaseCommit); err != nil {
		return nil, process05PausedSince(ctx, r, parent.RunID, req.Task.PlanTaskID, err)
	}
	current, err := r.Execution().Engine().GetRun(ctx, parent.RunID)
	if err != nil {
		return nil, err
	}
	return &current, nil
}

func (r *Runtime) openProcess05TaskLane(ctx context.Context, run marshal.Run, req driver.Request, parent *execution.ExecutionRun) (*execution.ExecutionRun, error) {
	if !run.Process05Parallel {
		return parent, nil
	}
	rework := taskLaneRework(req.Task)
	if rework > 0 && rework == req.Task.PriorRunLaneAttempts {
		// This is the new run's first attempt. Its base was admitted against
		// this run's integration head above. The old run's task base can
		// belong to a different integration history.
		lane, err := r.Execution().Engine().OpenReplannedTaskLane(ctx, parent.RunID, req.Task.PlanTaskID, req.Task.BaseCommit, rework)
		if err != nil {
			return nil, process05PausedSince(ctx, r, parent.RunID, req.Task.PlanTaskID, err)
		}
		return lane, nil
	}
	if rework > 0 {
		// A rework is built on the run's current merged work (admitLaunchBase
		// pinned it above). When siblings merged since the previous attempt,
		// its base moved forward: the engine records the advance, so the
		// next lane opens there instead of refusing every retry.
		if current, err := r.Execution().Engine().GetRun(ctx, parent.RunID); err == nil && current.TaskLanes[req.Task.PlanTaskID] != "" {
			if err := r.Execution().Engine().AdvanceTaskLaneBase(ctx, parent.RunID, req.Task.PlanTaskID, req.Task.BaseCommit); err != nil {
				return nil, process05PausedSince(ctx, r, parent.RunID, req.Task.PlanTaskID, err)
			}
		}
	}
	lane, err := r.Execution().Engine().OpenTaskLaneRework(ctx, parent.RunID, req.Task.PlanTaskID, req.Task.BaseCommit, rework)
	if err != nil {
		return nil, process05PausedSince(ctx, r, parent.RunID, req.Task.PlanTaskID, err)
	}
	return lane, nil
}

// process05PausedSince reports a lane that could not open because the person
// paused the run after it was read as the same paused stop as above: no lane
// ran, so the attempt is not a worker failure.
func process05PausedSince(ctx context.Context, r *Runtime, parentID, taskID string, cause error) error {
	if current, err := r.Execution().GetRun(ctx, parentID); err == nil && current.State == execution.RunPaused {
		return fmt.Errorf("%w: execution run %s was paused, so no lane opened for %s (%v)", ErrProcess05Paused, parentID, taskID, cause)
	}
	return cause
}

// closeOrphanProcess05Lane closes the task's current lane attempt when a
// restart left it recorded as running with no executor: Marshal was stopped
// while the worker ran. Only the project's lifecycle owner may close it (the
// kernel owner lock: no other live runtime can be executing the lane), and
// the engine refuses a lane this runtime still executes or whose native
// provider turn is live. The lane keeps its worktree and evidence.
func (r *Runtime) closeOrphanProcess05Lane(ctx context.Context, run marshal.Run, task marshal.Task) error {
	if r.runtimeInstanceID != "" {
		if err := r.requireLifecycleOwner(); err != nil {
			return err
		}
	}
	if !run.Process05Bound || !run.Process05Parallel || task.Mode != marshal.Governed {
		return fmt.Errorf("%w: task has no Process05 lane", execution.ErrRunInvalid)
	}
	parts, err := r.process05Runs(ctx, run)
	if err != nil {
		return err
	}
	if len(parts) == 0 {
		return fmt.Errorf("%w: no execution parent for the run", execution.ErrRunConflict)
	}
	_, err = r.Execution().Engine().ReconcileOrphanTaskLane(ctx, parts[0].RunID, task.PlanTaskID, taskLaneRework(task))
	return err
}

// taskExecutionID is the canonical run the task's current attempt ran in: its
// lane in a parallel plan, "" when the attempt has none, else the root.
func taskExecutionID(root execution.ExecutionRun, run marshal.Run, task marshal.Task) string {
	if !run.Process05Parallel {
		return root.RunID
	}
	if id := execution.TaskLaneID(root.RunID, task.PlanTaskID, taskLaneRework(task)); root.TaskLanes[task.PlanTaskID] == id {
		return id
	}
	return ""
}

// retireInterruptedLane moves the task past its closed, interrupted
// attempt: the next dispatch opens the following lane.
func retireInterruptedLane(t *marshal.Task) { t.LaneReworkBase++ }

// continuePriorTaskLanes numbers a newly bound run's task attempts after the
// attempts an earlier run of the same approved plan already made. Process 05
// keeps one execution parent per approved plan version and goal revision
// (StartRunBound), so a second Marshal run of that plan (/marshal use-plan)
// shares its task lanes. Its first attempt of a task is the next attempt after
// the parent's newest one: it never reopens an earlier run's lane, and lane
// admission keeps its order. Returns and the rework limit still count only
// this run's returns.
func continuePriorTaskLanes(ctx context.Context, s *MarshalService, run *marshal.Run, goal model.GoalContract, projectID projectid.ID) error {
	if s.runtime == nil || !run.Process05Bound || !run.Process05Parallel {
		return nil
	}
	service := s.runtime.Execution()
	if service == nil {
		return nil
	}
	runs, err := service.ListRuns(ctx)
	if err != nil {
		return err
	}
	for _, parent := range runs {
		if parent.ParentRunID != "" || len(parent.TaskLanes) == 0 || parent.SessionID != goal.SessionID || parent.ProjectID != projectID || parent.GoalID != goal.ID || parent.GoalRevision != goal.Revision || parent.PlanID != run.PlanID || parent.PlanVersion != run.PlanVersion {
			continue
		}
		for i := range run.Tasks {
			id := run.Tasks[i].PlanTaskID
			lane := parent.TaskLanes[id]
			if lane == "" {
				continue
			}
			attempt, ok := execution.TaskLaneAttempt(parent.RunID, id, lane)
			if !ok {
				return fmt.Errorf("%w: task %s has a lane outside its approved attempts", execution.ErrRunConflict, id)
			}
			run.Tasks[i].PriorRunLaneAttempts = attempt + 1
		}
	}
	return nil
}

func approvedProcess05Parallel(p plan.ExecutionPlan) bool {
	if p.Mode != plan.ModeUltra {
		return false
	}
	if p.State != "" && p.State != plan.StateApproved {
		return false
	}
	if p.State == plan.StateApproved {
		if p.ApprovedScope == nil || p.ApprovedScope.Mode != plan.ModeUltra {
			return false
		}
		if p.ApprovalScopeDigest == "" || p.ApprovalScopeDigest != p.ApprovedScope.Digest() {
			return false
		}
		return true
	}
	if p.ApprovedScope != nil {
		if p.ApprovedScope.Mode != plan.ModeUltra {
			return false
		}
		if p.ApprovalScopeDigest != "" && p.ApprovalScopeDigest != p.ApprovedScope.Digest() {
			return false
		}
		return true
	}
	return p.ApprovalScopeDigest == ""
}

func bindPrivateProcess05Parallel(run *marshal.Run, p plan.ExecutionPlan) {
	run.Process05Parallel = approvedProcess05Parallel(p)
}

// parkedTaskLaneBase is the base of task's lane for this attempt when the
// lane is open but its worker never started: Stop parked it before its turn
// (parkPausedTask). Its next dispatch continues that lane, so it is admitted
// on the lane's own base, as a lane that waited for a slot is, even when a
// sibling merged meanwhile. "" when there is no such lane.
func (s *MarshalService) parkedTaskLaneBase(ctx context.Context, run marshal.Run, task marshal.Task) string {
	if s == nil || s.runtime == nil || !run.Process05Bound || !run.Process05Parallel || task.Mode != marshal.Governed || task.State != marshal.Queued ||
		task.ResultCommit != "" || task.FailedAttemptCommit != "" {
		return ""
	}
	parts, err := s.runtime.process05Runs(ctx, run)
	if err != nil || len(parts) == 0 {
		return ""
	}
	parent := parts[0]
	laneID := parent.TaskLanes[task.PlanTaskID]
	if laneID == "" || laneID != execution.TaskLaneID(parent.RunID, task.PlanTaskID, taskLaneRework(task)) {
		return ""
	}
	for _, lane := range parts[1:] {
		if lane.RunID != laneID {
			continue
		}
		lt, ok := lane.Tasks[task.PlanTaskID]
		if !ok || lane.State.IsTerminal() || lt.Attempts != 0 || lt.NativeTurn != nil || lt.State == execution.TaskRunning ||
			lt.State == execution.TaskCompletedPendingVerify || lt.State.IsTerminal() {
			return ""
		}
		return lane.BaseCommit
	}
	return ""
}

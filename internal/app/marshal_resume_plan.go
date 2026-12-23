package app

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"time"

	"github.com/Zen1th53/marshal/internal/events"
	"github.com/Zen1th53/marshal/internal/marshal"
	"github.com/Zen1th53/marshal/internal/model"
	"github.com/Zen1th53/marshal/internal/plan"
)

var errNoApprovedAmendment = errors.New("no approved amended plan is ready for this paused run")

// CanEditPausedPlan reports whether drafting can continue on the paused run.
func CanEditPausedPlan(run marshal.Run) bool {
	return CanUseAmendedPlan(run) || run.State == marshal.Drafting && run.AmendmentPendingResume ||
		run.State == marshal.AwaitingUser && run.Pause != nil && run.Pause.Code == marshal.CodePlanCheckFix
}

// CanUseAmendedPlan identifies pauses that an approved amendment can resolve.
func CanUseAmendedPlan(run marshal.Run) bool {
	p := run.Pause
	if p == nil || run.Settings.EffectiveWorkMode() == marshal.WorkModeManual {
		return false
	}
	if run.State != marshal.AwaitingUser {
		return run.State == marshal.Drafting && p.Code == marshal.CodePlanCheckFix && run.PendingAmendment != nil && run.AmendmentPendingResume
	}
	if p.SafetyDecision() {
		return p.Code == marshal.CodeEscalated && p.Kind == marshal.SafetyDecisionKind &&
			(run.AmendmentPendingResume || run.ReworkDropTask() != "")
	}
	return p.Action == marshal.PauseUsePlan || p.Code == marshal.CodeReworkLimit
}

// ApprovedAmendment reads the exact active plan the pause card may offer.
func (s *MarshalService) ApprovedAmendment(ctx context.Context, run marshal.Run) (plan.ExecutionPlan, error) {
	if !CanUseAmendedPlan(run) {
		return plan.ExecutionPlan{}, errNoApprovedAmendment
	}
	p, err := s.Store.GetActivePlan(ctx, s.CanonicalPlanProjectID())
	if err != nil {
		return plan.ExecutionPlan{}, err
	}
	return s.approvedAmendment(ctx, run, p)
}

func (s *MarshalService) approvedAmendment(ctx context.Context, run marshal.Run, p plan.ExecutionPlan) (plan.ExecutionPlan, error) {
	if !CanUseAmendedPlan(run) || p.State != plan.StateApproved || p.ID == run.PlanID && (p.Version < run.PlanVersion || p.Version == run.PlanVersion && !run.AmendmentPendingResume) {
		return plan.ExecutionPlan{}, errNoApprovedAmendment
	}
	previous, err := s.Store.GetPlan(ctx, run.PlanID, run.PlanVersion)
	if err != nil {
		return plan.ExecutionPlan{}, err
	}
	if p.Goal.GoalID == "" || p.Goal.GoalID != previous.Goal.GoalID || p.ProjectID != previous.ProjectID || p.Goal.Revision < previous.Goal.Revision {
		return plan.ExecutionPlan{}, errNoApprovedAmendment
	}
	if run.Pause.Code == marshal.CodePlanCheckFix {
		if !run.AmendmentPendingResume || p.ID != run.PlanID {
			return plan.ExecutionPlan{}, errNoApprovedAmendment
		}
		if p.Version != run.PlanVersion {
			// Standalone Process 04 approval writes the next version without
			// updating the paused run. Bind only the approval of its exact draft.
			expected, err := previous.Approve(s.clock())
			if run.PendingAmendment == nil || p.Version != run.PlanVersion+1 || err != nil || p.ApprovalScopeDigest != expected.ApprovalScopeDigest {
				return plan.ExecutionPlan{}, errNoApprovedAmendment
			}
		}
	}
	return p, nil
}

func (s *MarshalService) finishApprovedAmendment(ctx context.Context, runID string, run marshal.Run, rev int64, p plan.ExecutionPlan) (marshal.Run, error) {
	if pause := run.Pause; pause != nil && pause.Code == marshal.CodePlanCheckFix {
		tasks := run.PlanReviewTasks()
		i := taskIndex(marshal.Run{Tasks: tasks}, pause.TaskID)
		if i < 0 || tasks[i].State != marshal.HandedIn {
			return run, model.ErrConflict
		}
		for _, task := range tasks {
			var commands []string
			for _, check := range task.Checks {
				commands = append(commands, check.Command)
			}
			if !slices.Equal(commands, p.Checks[task.PlanTaskID]) {
				return run, model.ErrConflict
			}
		}
		if run.PendingAmendment != nil {
			j := taskIndex(run, pause.TaskID)
			if j < 0 || run.Tasks[j].State != marshal.HandedIn || !samePlanCheckTask(pause, run.Tasks[j], tasks[i]) {
				return run, model.ErrConflict
			}
			// Older persisted drafts may carry the corrected checks without
			// the recheck marker. Set it when binding the approved revision.
			task := run.Tasks[j]
			task.Checks, task.PlanCheckRecheck = tasks[i].Checks, true
			tasks = slices.Clone(tasks)
			tasks[i] = task
			run.Tasks = tasks
			run.PendingAmendment = nil
			run.PlanVersion = p.Version
			run.ReviewPolicy = marshal.NewReviewPolicySnapshot(run.EffectiveReviewPolicy(), p.ApprovalScopeDigest, "process04", s.clock())
			run.ApprovalScopeDigest = marshalApprovalDigest(p.ApprovalScopeDigest, run)
		} else if !tasks[i].PlanCheckRecheck {
			return run, model.ErrConflict
		}
	}
	run.Pause, run.CloseAuthorization = nil, nil
	run.AmendmentPendingResume = false
	run.State = marshal.Approved
	event, err := s.decisionEvent(runID, "", events.EventTypeMarshalPlanAmended, map[string]any{"plan_version": p.Version, "resumed": true})
	if err != nil {
		return run, err
	}
	return run, s.Store.SaveMarshalPlanRebind(ctx, s.ProjectID, runID, p, run, rev, event)
}

// ErrPlanChangeWaits refuses a changed plan while the run has work in flight.
// Nothing is stored: the same plan can be taken when that work ends.
var ErrPlanChangeWaits = errors.New("the run has work in progress and nothing was changed; publish the changed plan again when that work ends")

// planChangeGrace is how long a changed plan waits for a command that holds
// the run for a moment. A draft can be saved once per context read, so a
// passing command must not cost the owner the change.
const planChangeGrace = 3 * time.Second

// takesPlanChange reports whether a changed plan for the same goal continues
// this open Auto run. A draft nobody approved yet is replaced instead, and a
// paused run that already takes amendments has its own path.
func takesPlanChange(run marshal.Run) bool {
	return run.Settings.EffectiveWorkMode() == marshal.WorkModeAuto && !CanEditPausedPlan(run) &&
		run.State != marshal.Closed && run.State != marshal.Drafting
}

// deliveredFinalCheck is the commit an Auto close records its passed final
// check on, "" when that check did not run in full. The close guard derives
// the closed run from the same rule.
func deliveredFinalCheck(run marshal.Run, checksOnly bool, head string) string {
	if checksOnly || run.FinalCheckSkipped || run.Settings.EffectiveWorkMode() == marshal.WorkModeManual {
		return ""
	}
	return head
}

// changesMergedWork reports an amendment that changes or removes a merged
// task: it is built on the merged work, never by starting over from the base.
func changesMergedWork(run marshal.Run, tasks []marshal.Task) bool {
	keep, _ := keepsMergedWork(run.Tasks, tasks)
	return !keep && takesPlanChange(run)
}

// planChangeBlocked says why the open run cannot take a changed plan now.
func (s *MarshalService) planChangeBlocked(runID string, run marshal.Run) error {
	if run.Pause != nil && run.Pause.SafetyDecision() || len(run.DeferredSafetyPauses) != 0 {
		return errors.New("answer the run's safety card first, then publish the changed plan again")
	}
	if run.Operation != nil {
		return ErrPlanChangeWaits
	}
	for _, slot := range run.Slots {
		if slot.Active() {
			return ErrPlanChangeWaits
		}
	}
	executing := s.ActiveExecution(runID) != ""
	for _, task := range run.Tasks {
		if task.State == marshal.Dispatched || task.StaleProcessExitUnverified ||
			executing && (task.State == marshal.HandedIn || task.State == marshal.Accepted) {
			return ErrPlanChangeWaits
		}
	}
	return nil
}

// changeOpenPlan stores a changed plan on the open run. An execution that
// only waits, for example at the delivery card, does not hold the writer: it
// is woken, sees the changed revision and withdraws its card.
func (s *MarshalService) changeOpenPlan(ctx context.Context, runID, goal string, d MarshalDraft) (marshal.Run, error) {
	w := s.runWriter(runID)
	for deadline := time.Now().Add(planChangeGrace); !w.mu.TryLock(); {
		if ctx.Err() != nil {
			return marshal.Run{}, ctx.Err()
		}
		if time.Now().After(deadline) {
			return marshal.Run{}, ErrPlanChangeWaits
		}
		time.Sleep(20 * time.Millisecond)
	}
	defer w.mu.Unlock()
	run, rev, err := s.load(ctx, runID)
	if err != nil {
		return run, err
	}
	if !takesPlanChange(run) {
		return run, model.ErrConflict
	}
	if err := s.planChangeBlocked(runID, run); err != nil {
		return run, err
	}
	changed := run
	changed.GoalBinding = goal
	next, err := s.savePausedPlanDraft(ctx, runID, changed, rev, d)
	if err != nil {
		return run, err
	}
	w.wakeWaiter()
	return next, nil
}

// DraftTarget is what a published draft does to the run it was drafted beside.
type DraftTarget int

const (
	// DraftNewRun: the draft starts a run of its own.
	DraftNewRun DraftTarget = iota
	// DraftSameRun: the draft changes the plan of the open run.
	DraftSameRun
	// DraftWaits: the open run has work in progress, so the draft stays
	// published and is taken when that work ends.
	DraftWaits
)

// PlanDraftTarget decides where a draft published beside runID goes. goalID
// is the goal it was drafted for, "" when the edition does not bind one: the
// draft then belongs to the open run when it still names its merged tasks.
func (s *MarshalService) PlanDraftTarget(ctx context.Context, runID, goalID string, draft MarshalDraft) (DraftTarget, error) {
	run, _, err := s.load(ctx, runID)
	if errors.Is(err, model.ErrNotFound) {
		return DraftNewRun, nil
	}
	if err != nil {
		return DraftNewRun, err
	}
	paused := CanEditPausedPlan(run)
	if !paused && !takesPlanChange(run) {
		return DraftNewRun, nil
	}
	same, bound, err := s.draftHasRunGoal(ctx, run, goalID, draft)
	if err != nil {
		return DraftNewRun, err
	}
	if paused && (same || !bound) {
		return DraftSameRun, nil
	}
	if !same {
		if s.ActiveExecution(runID) != "" {
			return DraftWaits, nil
		}
		return DraftNewRun, nil
	}
	if errors.Is(s.planChangeBlocked(runID, run), ErrPlanChangeWaits) {
		return DraftWaits, nil
	}
	// An execution keeps the run's writer while it works, also through the
	// final check, where no task shows it. It lets go only while it waits.
	if w := s.runWriter(runID); !w.mu.TryLock() {
		return DraftWaits, nil
	} else {
		w.mu.Unlock()
	}
	return DraftSameRun, nil
}

// draftHasRunGoal reports whether the draft was drafted for the run's goal,
// and whether a goal contract decided that.
func (s *MarshalService) draftHasRunGoal(ctx context.Context, run marshal.Run, goalID string, draft MarshalDraft) (same, bound bool, err error) {
	previous, err := s.Store.GetPlan(ctx, run.PlanID, run.PlanVersion)
	if err != nil {
		return false, false, err
	}
	if goalID != "" && previous.Goal.RequestDigest != "" {
		return goalID == previous.Goal.GoalID, true, nil
	}
	// No goal contract is bound: the plan belongs to this run when it still
	// names every task the run has merged.
	return !slices.ContainsFunc(run.Tasks, func(task marshal.Task) bool {
		return task.State == marshal.Merged && taskIndex(marshal.Run{Tasks: draft.Tasks}, task.PlanTaskID) < 0
	}), false, nil
}

// SameGoalRun reports whether the draft was drafted for the goal of runID.
func (s *MarshalService) SameGoalRun(ctx context.Context, runID, goalID string, draft MarshalDraft) bool {
	run, _, err := s.load(ctx, runID)
	if err != nil {
		return false
	}
	same, _, err := s.draftHasRunGoal(ctx, run, goalID, draft)
	return err == nil && same
}

func (s *MarshalService) savePausedPlanDraft(ctx context.Context, runID string, run marshal.Run, rev int64, d MarshalDraft) (marshal.Run, error) {
	previous, err := s.Store.GetPlan(ctx, run.PlanID, run.PlanVersion)
	if err != nil {
		return run, err
	}
	p := d.Plan
	if !run.Process05Bound && p.Goal.RequestDigest == "" {
		p.Goal = previous.Goal
	}
	if p.Goal.GoalID != previous.Goal.GoalID || p.Goal.Revision < previous.Goal.Revision {
		return run, errors.New("the draft is for a different goal")
	}
	sourceVersion := run.PlanVersion
	if run.PendingAmendment != nil {
		sourceVersion = run.PendingAmendment.SourcePlanVersion
	}
	if !CanEditPausedPlan(run) {
		// The owner changes the plan of an open run. The approval card reads
		// this pause; it is saved together with the draft it belongs to. A
		// stop the owner had asked for is answered by the new plan.
		run.CommandFence, run.OwnerDeliveryException = "", ""
		run.Pause = &marshal.Pause{Code: marshal.CodeOwnerChange, Action: marshal.PauseUsePlan,
			Reason:      "You asked for a change before delivery.",
			Resolutions: []string{"Approve the changed plan to continue on the merged work, or type /marshal close to end the run without delivering."}}
	}
	source := run
	source.PlanVersion = sourceVersion
	next, _, err := s.mapPausedPlanTasks(ctx, runID, source, d.Tasks, rev)
	if err != nil {
		return run, err
	}
	d.Tasks = next
	if err := s.preflightDraft(ctx, runID, run.BaseCommit, d); err != nil {
		return run, err
	}
	s.assignPauseNotice(ctx, runID, &run)
	p.ID, p.Version, p.Supersedes = previous.ID, previous.Version+1, previous.Version
	run.PlanVersion, run.Pack = p.Version, d.Pack
	run.PendingAmendment = &marshal.PausedPlanDraft{SourcePlanVersion: sourceVersion, Tasks: next}
	run.State, run.AmendmentPendingResume = marshal.Drafting, true
	run.ApprovalScopeDigest = ""
	run.CloseAuthorization, run.ChecksOnly, run.DesignReview = nil, nil, nil
	run.ManualVerificationCommit = ""
	setFinalChecks(&run, false, nil)
	event, err := s.decisionEvent(runID, "", events.EventTypeMarshalPlanAmended, map[string]any{"plan_version": p.Version, "draft": true})
	if err != nil {
		return run, err
	}
	return run, s.Store.SaveMarshalPlanState(ctx, s.ProjectID, runID, p, previous.Version, run, rev, &event)
}

func (s *MarshalService) resumeApprovedAmendment(ctx context.Context, runID string, run marshal.Run, rev int64, p plan.ExecutionPlan, goal model.GoalContract, ordered []plan.Task) (marshal.Run, error) {
	tasks, err := s.approvedPlanTasks(p, ordered, runID, run.BaseCommit)
	if err != nil {
		return run, err
	}
	before := runDesignDraftDigest(run)
	source := run
	if run.PendingAmendment != nil {
		source.PlanVersion = run.PendingAmendment.SourcePlanVersion
	}
	tasks, removed, err := s.mapPausedPlanTasks(ctx, runID, source, tasks, rev)
	if err != nil {
		return run, err
	}
	run.Tasks = tasks
	run.PendingAmendment = nil
	run.AmendmentPendingResume = false
	run.TaskArtifactRevision = nextTaskArtifactRevision(run, rev)
	run.PlanID, run.PlanVersion = p.ID, p.Version
	run.GoalBinding = goal.OriginalRequest
	run.Process05Bound = true
	bindPrivateProcess05Parallel(&run, p)
	if err := instructionsPresent(run, run.Tasks); err != nil {
		return run, err
	}
	if runDesignDraftDigest(run) != before {
		run.DesignReview = nil
	}
	if err := validateRunDesignReview(run); err != nil {
		return run, err
	}
	if err := s.checkGoverningIntegrity(ctx, runID, run); err != nil {
		return run, err
	}
	run.ReviewPolicy = marshal.NewReviewPolicySnapshot(run.EffectiveReviewPolicy(), p.ApprovalScopeDigest, "process04", s.clock())
	run.ApprovalScopeDigest = marshalApprovalDigest(p.ApprovalScopeDigest, run)
	run.Pause, run.CloseAuthorization, run.ChecksOnly = nil, nil, nil
	run.ManualVerificationCommit = ""
	setFinalChecks(&run, false, nil)
	run.State = marshal.Approved
	event, err := s.decisionEvent(runID, "", events.EventTypeMarshalPlanAmended, map[string]any{"plan_id": p.ID, "plan_version": p.Version, "removed_tasks": removed})
	if err != nil {
		return run, err
	}
	return run, s.Store.SaveMarshalPlanRebind(ctx, s.ProjectID, runID, p, run, rev, event)
}

func nextTaskArtifactRevision(run marshal.Run, rev int64) int64 {
	return max(run.TaskArtifactRevision, run.ArtifactRevision, run.PlanVersion, rev) + 1
}

// mapPausedPlanTasks keeps runtime state for the same work and allocates a
// distinct branch for new work. Removed tasks retain their stored artifacts.
func (s *MarshalService) mapPausedPlanTasks(ctx context.Context, runID string, run marshal.Run, tasks []marshal.Task, rev int64) ([]marshal.Task, []string, error) {
	if err := unfinishedMarshalOperation(run); err != nil {
		return nil, nil, err
	}
	if run.CommandFence != "" || len(run.DeferredSafetyPauses) != 0 {
		return nil, nil, model.ErrConflict
	}
	for _, slot := range run.Slots {
		if slot.Active() {
			return nil, nil, errors.New("wait for active workers to finish before using the amended plan")
		}
	}
	var removed []string
	for _, old := range run.Tasks {
		if old.State == marshal.Dispatched || old.StaleProcessExitUnverified {
			return nil, nil, errors.New("settle the active task before using the amended plan")
		}
		if taskIndex(marshal.Run{Tasks: tasks}, old.PlanTaskID) >= 0 {
			continue
		}
		if old.State == marshal.Merged {
			return nil, nil, fmt.Errorf("the amended plan must keep merged task %s", old.PlanTaskID)
		}
		removed = append(removed, old.PlanTaskID)
	}
	artifactRev := nextTaskArtifactRevision(run, rev)
	tasks = slices.Clone(tasks)
	for i, task := range tasks {
		j := taskIndex(run, task.PlanTaskID)
		if j >= 0 {
			old := run.Tasks[j]
			if run.Pause != nil && run.Pause.Code == marshal.CodePlanCheckFix && run.Pause.TaskID == task.PlanTaskID {
				if old.State != marshal.HandedIn || !samePlanCheckTask(run.Pause, old, task) {
					return nil, nil, errors.New("the plan check fix must preserve the handed-in task and correct its checks")
				}
				old.Checks, old.PlanCheckRecheck = task.Checks, true
				tasks[i] = old
				continue
			}
			// The owner approves a changed plan for the whole run, so a task
			// that had stopped for the owner starts again with it.
			restart := old.State == marshal.Escalated && run.Pause != nil && run.Pause.Code == marshal.CodeOwnerChange
			if marshal.TaskDefinitionUnchanged(old, task) && !restart {
				if pause := run.Pause; pause != nil && pause.TaskID == task.PlanTaskID &&
					(pause.Code == marshal.CodeReworkLimit || pause.Code == marshal.CodeGovernedRework || pause.Code == marshal.CodeEscalated) &&
					(old.State == marshal.Returned || old.State == marshal.Reassigned || old.State == marshal.Escalated) {
					return nil, nil, fmt.Errorf("change the definition of %s to resolve its rework stop", task.PlanTaskID)
				}
				old.Title = task.Title
				if old.State == marshal.Merged && !old.CarriedResult {
					old.CarriedResult = true
					old.CarriedCanonicalTaskID = canonicalPlanTaskID(run.PlanID, run.PlanVersion, old.PlanTaskID)
				}
				tasks[i] = old
				continue
			}
			task.PriorMergedResults = append([]string(nil), old.PriorMergedResults...)
			if old.State == marshal.Merged {
				task.PriorMergedResults = append(task.PriorMergedResults, old.ResultCommit)
			}
		}
		attempt, err := s.Store.MarshalLastAttempt(ctx, runID, task.PlanTaskID)
		if err != nil {
			return nil, nil, err
		}
		task.EvidenceAttemptBase = attempt
		task.Branch = marshalTaskBranch(runID, task.PlanTaskID, artifactRev)
		task.BaseCommit = run.BaseCommit
		if err := marshal.ResetTaskForAmendment(&task); err != nil {
			return nil, nil, err
		}
		tasks[i] = task
	}
	return tasks, removed, nil
}

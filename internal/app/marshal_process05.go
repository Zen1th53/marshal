package app

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"strings"
	"time"

	"github.com/Zen1th53/marshal/internal/execution"
	"github.com/Zen1th53/marshal/internal/marshal"
	"github.com/Zen1th53/marshal/internal/marshal/driver"
	"github.com/Zen1th53/marshal/internal/model"
	"github.com/Zen1th53/marshal/internal/plan"
	"github.com/Zen1th53/marshal/internal/risk"
	"github.com/Zen1th53/marshal/internal/workerterminal"
	"github.com/Zen1th53/marshal/internal/worktree"
)

// ErrProcess05Admission identifies a deterministic dispatch mismatch before
// provider execution. Orchestration can report it without spending infra retries.
var ErrProcess05Admission = errors.New("process 05: dispatch admission refused")

// ErrProcess05Paused is a dispatch that stopped because the person paused
// the execution run its task runs in before the task finished. It is not a
// failure: the task goes back to waiting, with no rework counted, and the
// next dispatch after resume continues the same lane (parkPausedTask).
var ErrProcess05Paused = errors.New("process 05: the run is paused")

// The immutable risk assessment binds the worktree. Each task lane and each
// replacement worktree for a serial dependency return has its own identity.
func process05RiskAssessmentID(provider, canonicalTaskID string, task execution.TaskExecution) risk.AssessmentID {
	id := "process05-" + provider + "-" + canonicalTaskID
	if strings.HasPrefix(task.RunID, "lane-") {
		id += "-" + task.RunID
	} else if task.DependencyReturnCommit != "" {
		id += fmt.Sprintf("-retry-%d", task.InterruptedAttempt)
	}
	return risk.AssessmentID(id)
}

// marshalProcess05Run executes one Marshal task only when it is exactly the
// active Process 04 plan. Process 05 owns worker execution and its worktree;
// Marshal imports only the completed commit into its task branch.
func (r *Runtime) marshalProcess05Run(s *MarshalService) driver.GovernedRunner {
	return func(ctx context.Context, req driver.Request) ([]marshal.CommandRecord, error) {
		if req.RunID == "" {
			return nil, fmt.Errorf("%w: missing Marshal run identity", ErrProcess05Admission)
		}
		run, err := s.Snapshot(ctx, req.RunID)
		if err != nil {
			return nil, err
		}
		run = rebuildLaunchRun(run, req)
		storedIndex := taskIndex(run, req.Task.PlanTaskID)
		if storedIndex < 0 {
			return nil, admissionMismatch("stored plan task ID", req.Task.PlanTaskID, "missing from Marshal run "+req.RunID)
		}
		stored := run.Tasks[storedIndex]
		switch {
		case stored.Mode != marshal.Governed:
			return nil, admissionMismatch("stored task mode", marshal.Governed, stored.Mode)
		case stored.EffectiveType() != req.Task.EffectiveType():
			return nil, admissionMismatch("dispatch task type", stored.EffectiveType(), req.Task.EffectiveType())
		case stored.Title != req.Task.Title:
			return nil, admissionMismatch("dispatch title", stored.Title, req.Task.Title)
		case stored.Worker != req.Task.Worker:
			return nil, admissionMismatch("dispatch worker", stored.Worker, req.Task.Worker)
		case stored.Branch != req.Task.Branch:
			return nil, admissionMismatch("dispatch branch", stored.Branch, req.Task.Branch)
		case stored.PriorRunLaneAttempts != req.Task.PriorRunLaneAttempts:
			return nil, admissionMismatch("dispatch first lane attempt", stored.PriorRunLaneAttempts, req.Task.PriorRunLaneAttempts)
		case !sameStrings(stored.Files, req.Task.Files):
			return nil, admissionMismatch("dispatch files", stored.Files, req.Task.Files)
		case !sameStrings(stored.Criteria, req.Task.Criteria):
			return nil, admissionMismatch("dispatch criteria", stored.Criteria, req.Task.Criteria)
		case len(stored.Checks) != len(req.Task.Checks):
			return nil, admissionMismatch("dispatch check count", len(stored.Checks), len(req.Task.Checks))
		}
		for i, check := range stored.Checks {
			got := req.Task.Checks[i]
			if check.Command != got.Command {
				return nil, admissionMismatch(fmt.Sprintf("dispatch check %d command", i+1), check.Command, got.Command)
			}
			if !sameStrings(check.Criteria, got.Criteria) {
				return nil, admissionMismatch(fmt.Sprintf("dispatch check %d criteria", i+1), check.Criteria, got.Criteria)
			}
		}
		expectedWorktree := filepath.Join(s.Worktrees, taskArtifactID(req.RunID, stored))
		actual, err := filepath.EvalSymlinks(req.Worktree)
		if err != nil {
			return nil, admissionMismatch("dispatch worktree", expectedWorktree, fmt.Sprintf("%s (%v)", req.Worktree, err))
		}
		expected, err := filepath.EvalSymlinks(expectedWorktree)
		if err != nil {
			return nil, admissionMismatch("reserved worktree", expectedWorktree, err.Error())
		}
		if actual != expected {
			return nil, admissionMismatch("dispatch worktree", expected, actual)
		}
		p, err := s.Store.GetPlan(ctx, run.PlanID, run.PlanVersion)
		if err != nil {
			return nil, err
		}
		if p.State != plan.StateApproved {
			return nil, admissionMismatch("Process 04 plan state", plan.StateApproved, p.State)
		}
		if len(p.Tasks) != len(run.Tasks) {
			return nil, admissionMismatch("Marshal task count", len(p.Tasks), len(run.Tasks))
		}
		var approvedTask *plan.Task
		for i := range p.Tasks {
			if p.Tasks[i].ID == req.Task.PlanTaskID {
				approvedTask = &p.Tasks[i]
			}
		}
		switch {
		case approvedTask == nil:
			return nil, admissionMismatch("approved plan task ID", req.Task.PlanTaskID, "missing from Process 04 plan")
		case approvedTask.Title != req.Task.Title:
			return nil, admissionMismatch("approved task title", approvedTask.Title, req.Task.Title)
		case !sameStrings(approvedTask.Paths, req.Task.Files):
			return nil, admissionMismatch("approved task paths", approvedTask.Paths, req.Task.Files)
		case !sameStrings(approvedTask.Criteria, req.Task.Criteria):
			return nil, admissionMismatch("approved task criteria", approvedTask.Criteria, req.Task.Criteria)
		case !sameStrings(approvedTask.DependsOn, req.Task.DependsOn):
			return nil, admissionMismatch("approved task dependencies", approvedTask.DependsOn, req.Task.DependsOn)
		}
		commands := make([]string, 0, len(req.Task.Checks))
		for _, check := range req.Task.Checks {
			commands = append(commands, check.Command)
		}
		if !sameStrings(p.Checks[req.Task.PlanTaskID], commands) {
			return nil, admissionMismatch("approved task check commands", p.Checks[req.Task.PlanTaskID], commands)
		}
		planProjectID := s.CanonicalPlanProjectID()
		active, err := s.Store.GetActivePlan(ctx, planProjectID)
		expectedPlan := fmt.Sprintf("%s v%d", p.ID, p.Version)
		if err != nil {
			return nil, admissionMismatch("active plan", expectedPlan, err.Error())
		}
		if active.ID != p.ID || active.Version != p.Version {
			return nil, admissionMismatch("active plan", expectedPlan, fmt.Sprintf("%s v%d", active.ID, active.Version))
		}
		goal, err := s.Store.GetGoalContract(ctx, p.Goal.GoalID, p.Goal.Revision)
		if err != nil {
			return nil, err
		}
		activeGoal, err := s.Store.GetActiveGoalContract(ctx, goal.SessionID)
		expectedGoal := fmt.Sprintf("%s r%d", goal.ID, goal.Revision)
		if err != nil {
			return nil, admissionMismatch("active goal", expectedGoal, err.Error())
		}
		if activeGoal.ID != goal.ID || activeGoal.Revision != goal.Revision {
			return nil, admissionMismatch("active goal", expectedGoal, fmt.Sprintf("%s r%d", activeGoal.ID, activeGoal.Revision))
		}
		if !goal.Confirmation.Settled() {
			return nil, admissionMismatch("goal confirmation", "settled", goal.Confirmation)
		}
		// The approved plan note and earlier return reasons travel inside the
		// provider context; the private plan pack is never in the worktree.
		brief, err := r.process05Brief(ctx, s, req.RunID, run, stored)
		if err != nil {
			return nil, err
		}
		service := r.Execution()
		if service == nil {
			return nil, errors.New("process 05: execution service is unavailable")
		}
		// The Process 04 -> 05 handoff is the durable evidence that this
		// exact approved plan and Goal revision were handed to execution;
		// review provenance later requires it. Recording it is idempotent.
		if _, err := r.Plans().Handoff(ctx, goal.SessionID, planProjectID); err != nil {
			return nil, fmt.Errorf("process 05: plan handoff: %w", err)
		}
		digest := fmt.Sprintf("%s/%s", p.Goal.RequestDigest, p.Goal.ConstraintDigest)
		p05, err := service.startMarshalPlanExecution(ctx, goal.SessionID, p, run, digest)
		if err != nil {
			return nil, err
		}
		// A new or resumed plan can have a READY root with retained merges
		// but no branch binding yet. Bind it before even the first model
		// change, which requires the current parent revision.
		p05, err = r.prepareProcess05TaskLaneParent(ctx, s, run, req, p05)
		if err != nil {
			return nil, err
		}
		p05, err = r.prepareProcess05ProviderSwitch(ctx, s, run, req, p05)
		if err != nil {
			return nil, err
		}
		// A worker the approved plan does not assign never opens a lane: the
		// mismatch is refused before any attempt exists. A provider failover
		// rebinds its own durable decision below.
		if task, ok := p05.Tasks[req.Task.PlanTaskID]; ok && !providerFailoverPending(req.Task) && task.AssignedHarness != req.Task.Worker {
			return nil, errGovernedHarnessDiffers
		}
		p05, err = r.openProcess05TaskLane(ctx, run, req, p05)
		if err != nil {
			return nil, err
		}
		p05, err = r.prepareProcess05ProviderFailover(ctx, s, run, req, p05)
		if err != nil {
			return nil, err
		}
		task, ok := p05.Tasks[req.Task.PlanTaskID]
		if !ok || task.AssignedHarness != req.Task.Worker {
			return nil, errGovernedHarnessDiffers
		}
		if req.Model != "" && task.AssignedModel != req.Model {
			return nil, admissionMismatch("bound builder model", req.Model, task.AssignedModel)
		}
		// The owner's order to build is the order for a new attempt: tasks
		// whose attempt is over become available again, and the new attempt
		// asks for its own approval below.
		// An interrupted attempt has its own requeue, which checks the cause
		// against the run as the interruption left it.
		if req.Task.InterruptedRetry == 0 {
			how := endedAttemptUnknown
			if ownerRebuildWorkspace(ctx, req.Task) {
				how = endedAttemptRebuild
			}
			if err := s.requeueEndedProcess05Tasks(ctx, run, req.Task.PlanTaskID, how); err != nil {
				return nil, err
			}
		}
		if observed, err := service.GetRun(ctx, p05.RunID); err != nil {
			return nil, err
		} else {
			p05, task = &observed, observed.Tasks[req.Task.PlanTaskID]
		}
		if task.State == execution.TaskCompletedPendingVerify && ownerRebuildWorkspace(ctx, req.Task) {
			return nil, fmt.Errorf("%w: rebuilding %s needs fresh execution authorization for the completed Process 05 task", ErrProcess05Admission, req.Task.PlanTaskID)
		}
		if err := workerterminal.ReportIdentity(ctx, workerterminal.Identity{ExecutionRunID: p05.RunID, CanonicalTaskID: task.CanonicalTaskID}); err != nil {
			return nil, err
		}
		executionBase := run.BaseCommit
		if p05.ParentRunID != "" {
			executionBase = req.Task.BaseCommit
		}
		if req.Task.InterruptedRetry != 0 && p05.ParentRunID == "" {
			if err := service.Engine().RequeueInterruptedTask(ctx, p05.RunID, req.Task.PlanTaskID, req.Task.BaseCommit, req.Task.InterruptedRetry); err != nil {
				return nil, err
			}
		}
		if req.Task.WaitForTask != "" && p05.ParentRunID == "" {
			if err := s.requeueSerialDependencyReturn(ctx, run, req, service.Engine(), p05.RunID); err != nil {
				return nil, err
			}
		}
		if p05.State == execution.RunReady {
			if err := service.SetPreserveBranch(ctx, p05.RunID, executionBase); err != nil {
				return nil, process05PauseConflict(ctx, service, p05.RunID, err)
			}
		} else if p05.Delivery != execution.DeliveryPreserveBranch || p05.BaseCommit != executionBase {
			return nil, errors.New("process 05: resumed run has a different branch binding")
		}
		// Extreme binds this dispatch to its approved plan; Community: no-op.
		if !marshal.ManualSafeguardsOptional && run.Settings.EffectiveWorkMode() == marshal.WorkModeManual {
			if id, _ := ctx.Value(activeManualAttemptKey{}).(string); id != "" {
				ctx = execution.WithManualTaskAttempt(ctx, id)
			}
		}
		executionCtx := withWorkerStall(r.privateApprovedPlanExecution(ctx, run, p05, req.Task.PlanTaskID), run.Settings)
		if req.Replay != nil {
			executionCtx = worktree.WithTaskReplay(executionCtx, req.Task.PlanTaskID, req.Replay)
		}
		executionCtx = withProcess05Brief(executionCtx, req.Task.PlanTaskID, brief)
		if choice := stored.WorkerChoiceFor(task.AssignedHarness); choice != nil {
			executionCtx = context.WithValue(executionCtx, process05WorkerChoiceKey{}, process05WorkerChoice{task.CanonicalTaskID, *choice})
		}
		completed, err := service.ExecuteTaskBound(executionCtx, p05.RunID, req.Task.PlanTaskID, req.Task.BaseCommit)
		if errors.Is(err, execution.ErrInvalidStateTransition) && strings.Contains(err.Error(), "already executing") {
			// A provider-native approval resumes its bound turn in the background.
			// The Marshal resume command waits for that same task's durable result.
			// No worker process starts here, so a supervised launch is unheld.
			driver.LaunchWithoutHold(ctx)
			ticker := time.NewTicker(250 * time.Millisecond)
			defer ticker.Stop()
			for {
				observed, getErr := service.GetRun(ctx, p05.RunID)
				completed, err = &observed, getErr
				if err != nil || completed.State == execution.RunPaused || completed.State == execution.RunDonePendingVerification || completed.State == execution.RunNeedsApproval || completed.State.IsTerminal() {
					break
				}
				select {
				case <-ctx.Done():
					return nil, ctx.Err()
				case <-ticker.C:
				}
			}
		}
		if errors.Is(err, execution.ErrRunConflict) {
			// The person's pause can win the lane's write while the lane is
			// still starting. Nothing ran, so the task waits as paused instead
			// of counting as a failed attempt.
			if observed, getErr := service.GetRun(ctx, p05.RunID); getErr == nil && observed.State == execution.RunPaused {
				if task := observed.Tasks[req.Task.PlanTaskID]; task.NativeTurn == nil && task.State != execution.TaskRunning && task.State != execution.TaskCompletedPendingVerify && !task.State.IsTerminal() {
					return nil, ErrProcess05Paused
				}
			}
		}
		if err == nil && completed != nil && completed.State == execution.RunPaused {
			if state := completed.Tasks[req.Task.PlanTaskID].State; state != execution.TaskCompletedPendingVerify && !state.IsTerminal() {
				return nil, ErrProcess05Paused
			}
		}
		err = r.process05ProviderFailure(ctx, req, completed, err)
		var interruption model.WorkerInterruption
		if err != nil {
			if completed != nil {
				interruption = completed.TaskInterruption(req.Task.PlanTaskID)
			}
			if interruption.Code() == "" {
				return nil, err
			}
		}
		result := completed.Tasks[req.Task.PlanTaskID]
		r.honeypotMu.Lock()
		trap := r.honeypots[result.WorktreePath]
		r.honeypotMu.Unlock()
		if result.State == execution.TaskCompletedPendingVerify && trap == nil {
			return nil, errors.New("honeypot: required scan identity unavailable after recovery")
		}
		if trap != nil {
			if err := r.checkHoneypot(ctx, req.Task.PlanTaskID, trap, nil, nil, EgressAlert{RunID: p05.RunID, TaskID: result.CanonicalTaskID, Worker: req.Task.Worker}); err != nil {
				return nil, err
			}
		}
		if err != nil {
			return nil, errors.Join(interruption, err)
		}
		if completed.State == execution.RunNeedsApproval && result.ApprovalID != "" {
			if approval, getErr := service.Engine().ApprovalManager().GetApproval(result.ApprovalID); getErr == nil && approval != nil {
				if err := r.RecordApprovalOpened(ctx, req.RunID, *approval); err != nil {
					return nil, err
				}
			}
			return nil, process05ApprovalRequired(completed.RunID, req.Task.PlanTaskID, result.ApprovalID)
		}
		if (completed.State != execution.RunDonePendingVerification && completed.State != execution.RunPaused) || result.State != execution.TaskCompletedPendingVerify || result.ResultCommit == "" || result.WorktreePath == "" {
			return nil, fmt.Errorf("process 05: task did not complete (run=%s task=%s)", completed.State, result.State)
		}
		if head, err := gitMarshal(ctx, result.WorktreePath, "rev-parse", "HEAD"); err != nil || head != result.ResultCommit {
			return nil, errors.New("process 05: result commit differs from its worktree")
		}
		if _, err := gitMarshal(ctx, result.WorktreePath, "merge-base", "--is-ancestor", req.Task.BaseCommit, result.ResultCommit); err != nil {
			return nil, errors.New("process 05: result is not based on the approved commit")
		}
		if head, err := gitMarshal(ctx, req.Worktree, "rev-parse", "HEAD"); err != nil || head != req.Task.BaseCommit {
			return nil, errors.New("process 05: Marshal task branch moved before import")
		}
		if status, err := gitMarshal(ctx, req.Worktree, "status", "--porcelain"); err != nil || status != "" {
			return nil, errors.New("process 05: Marshal task worktree changed before import")
		}
		observations, err := marshalProcess05Observations(completed, result)
		if err != nil {
			return nil, err
		}
		provenance, err := r.marshalProcess05Provenance(ctx, run, completed, result)
		if err != nil {
			return nil, err
		}
		r.honeypotMu.Lock()
		if trap != nil {
			r.honeypots[req.Worktree] = trap
		}
		r.honeypotMu.Unlock()
		if _, err := gitMarshal(ctx, req.Worktree, "reset", "--hard", result.ResultCommit); err != nil {
			return nil, err
		}
		if head, err := gitMarshal(ctx, filepath.Clean(req.Worktree), "rev-parse", "HEAD"); err != nil || head != result.ResultCommit {
			return nil, errors.New("process 05: imported commit does not match the governed result")
		}
		r.honeypotMu.Lock()
		r.honeypots[req.Worktree] = trap
		r.honeypotMu.Unlock()
		driver.ReportWorkerReply(ctx, marshalProcess05WorkerReply(completed, result))
		return marshalProcess05ReviewRecords(ctx, p05.RunID, result.ResultCommit, observations, provenance)
	}
}

// Publication stays inside the single-use governed callback. The driver keeps
// these runtime records separate from any similarly named worker output.
func marshalProcess05ReviewRecords(ctx context.Context, lane, result string, observations, provenance []marshal.CommandRecord) ([]marshal.CommandRecord, error) {
	records := append([]marshal.CommandRecord{{Command: "process05 " + lane, Output: "imported " + result}}, observations...)
	records = append(records, provenance...)
	if len(observations) > 0 || len(provenance) > 0 {
		if err := driver.ReportRuntimeObserved(ctx, records); err != nil {
			return nil, err
		}
	}
	return records, nil
}

// process05Runs is the canonical execution root bound to the Marshal run's
// approved plan, with its task lanes after it. It is empty when the run is
// not Process05-bound or no single root matches: required completion
// validation reports that case itself.
func (s *ExecutionService) startMarshalPlanExecution(ctx context.Context, sessionID string, p plan.ExecutionPlan, run marshal.Run, digest string) (*execution.ExecutionRun, error) {
	retained := retainedMarshalMerges(run)
	if len(retained) == 0 {
		return s.StartRunBound(ctx, sessionID, p.ProjectID, p.ID, p.Version, digest)
	}
	return s.startRun(ctx, sessionID, p.ProjectID, p.ID, p.Version, digest, execution.RetainedPlanWork{BaseCommit: run.BaseCommit, Merges: retained})
}

func retainedMarshalMerges(run marshal.Run) map[string]string {
	merges := make(map[string]string)
	for _, task := range run.Tasks {
		if task.State == marshal.Merged && task.CarriedResult {
			merges[task.PlanTaskID] = task.ResultCommit
		}
	}
	return merges
}

func (r *Runtime) process05Runs(ctx context.Context, run marshal.Run) ([]execution.ExecutionRun, error) {
	service := r.Execution()
	if !run.Process05Bound || service == nil {
		return nil, nil
	}
	runs, err := service.ListRuns(ctx)
	if err != nil {
		return nil, err
	}
	var roots []execution.ExecutionRun
	for _, candidate := range runs {
		if candidate.ParentRunID == "" && string(candidate.ProjectID) == r.ProjectIdentity() && candidate.PlanID == run.PlanID && candidate.PlanVersion == run.PlanVersion {
			roots = append(roots, candidate)
		}
	}
	if len(roots) != 1 {
		return nil, nil
	}
	parts := []execution.ExecutionRun{roots[0]}
	for _, laneID := range roots[0].TaskLanes {
		for _, candidate := range runs {
			if candidate.RunID == laneID && candidate.ParentRunID == roots[0].RunID {
				parts = append(parts, candidate)
			}
		}
	}
	return parts, nil
}

// A pause can win the state write between branch binding and task start.
// Keep that admitted attempt parked rather than counting it as a worker crash.
func process05PauseConflict(ctx context.Context, service *ExecutionService, runID string, cause error) error {
	if !errors.Is(cause, execution.ErrRunConflict) || !strings.Contains(cause.Error(), "version mismatch") {
		return cause
	}
	current, err := service.GetRun(ctx, runID)
	if err == nil && current.State == execution.RunPaused {
		return ErrProcess05Paused
	}
	return cause
}

// process05Paused reports whether the person left part of the run's
// canonical execution paused.
func (r *Runtime) process05Paused(ctx context.Context, run marshal.Run) bool {
	parts, err := r.process05Runs(ctx, run)
	if err != nil {
		return false
	}
	for _, part := range parts {
		if part.State == execution.RunPaused {
			return true
		}
	}
	return false
}

// process05RootRunning reports whether the root of the run's canonical
// execution exists and is not paused. A task lane left paused under such a
// root is continued by the Marshal's own dispatch.
func (r *Runtime) process05RootRunning(ctx context.Context, run marshal.Run) bool {
	parts, err := r.process05Runs(ctx, run)
	return err == nil && len(parts) > 0 && parts[0].State != execution.RunPaused
}

// resumePausedProcess05 resumes the root of the run's canonical execution
// when the person left it paused: the person's own resume of the Marshal's
// CodeExecutionPaused stop. Task lanes are not resumed here; the Marshal
// continues a lane under its own dispatch once the root runs again. It only
// changes the run state: no execution starts.
func (r *Runtime) resumePausedProcess05(ctx context.Context, run marshal.Run) error {
	parts, err := r.process05Runs(ctx, run)
	if err != nil || len(parts) == 0 || parts[0].State != execution.RunPaused {
		return err
	}
	_, err = r.Execution().Engine().ControlRun(ctx, parts[0].RunID, "resume", parts[0].Version)
	return err
}

// settleProcess05 ends each part of the run's canonical execution whose
// work all finished but that a pause left unended: a lane paused mid-turn
// finishes its turn and its task is accepted, yet the lane stays paused
// when the Marshal, not the person's resume, continued it. Lanes settle
// before the root, whose summary they update. It runs only where the run
// may continue (no hold of the person's pause), right before the run's
// completion is checked.
func (r *Runtime) settleProcess05(ctx context.Context, run marshal.Run) error {
	parts, err := r.process05Runs(ctx, run)
	if err != nil || len(parts) == 0 {
		return err
	}
	engine := r.Execution().Engine()
	for _, lane := range parts[1:] {
		if _, err := engine.SettleCompletedRun(ctx, lane.RunID); err != nil {
			return err
		}
	}
	_, err = engine.SettleCompletedRun(ctx, parts[0].RunID)
	return err
}

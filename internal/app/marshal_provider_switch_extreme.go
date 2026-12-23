//go:build !governed

package app

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"reflect"
	"time"

	"github.com/Zen1th53/marshal/internal/adapter/providers"
	"github.com/Zen1th53/marshal/internal/constitution"
	"github.com/Zen1th53/marshal/internal/events"
	"github.com/Zen1th53/marshal/internal/execution"
	"github.com/Zen1th53/marshal/internal/marshal"
	"github.com/Zen1th53/marshal/internal/marshal/driver"
)

// Model selection and base advancement precede OpenTaskLaneRework.
// Retire only the interrupted predecessor before either can block on it.
func (r *Runtime) reconcileInterruptedLane(ctx context.Context, parent *execution.ExecutionRun, task marshal.Task) error {
	id := task.PlanTaskID
	// A failed hand-in or a refused dispatch can advance the return
	// counter before its replacement lane opens. Trust the durable pointer.
	prior, ok := execution.TaskLaneAttempt(parent.RunID, id, parent.TaskLanes[id])
	if !ok || prior >= taskLaneRework(task) {
		return nil
	}
	engine := r.Execution().Engine()
	lane, err := engine.GetRun(ctx, parent.TaskLanes[id])
	if err != nil {
		return err
	}
	if lane.State != execution.RunRunning && lane.State != execution.RunCancelling {
		return nil
	}
	if err := r.requireLifecycleOwner(); err != nil {
		return err
	}
	_, err = engine.ReconcileOrphanTaskLane(ctx, parent.RunID, id, prior)
	return err
}

const rebindTries = 20

// rebindTaskLane runs rebind on the version of the lane parent the caller read.
// Tasks start side by side, and each one that opens its lane or ends raises the
// parent's version: when only another task did so in between, rebind runs again
// on the new version. A change to this task, or a refusal for another reason, is
// returned as it is.
func (r *Runtime) rebindTaskLane(ctx context.Context, read *execution.ExecutionRun, taskID string, rebind func(version int64) (*execution.ExecutionRun, error)) (*execution.ExecutionRun, error) {
	version := read.Version
	for try := 1; ; try++ {
		parent, err := rebind(version)
		if try == rebindTries || !errors.Is(err, execution.ErrRunConflict) {
			return parent, err
		}
		now, readErr := r.Execution().Engine().GetRun(ctx, read.RunID)
		if readErr != nil || now.Version == version || now.TaskLanes[taskID] != read.TaskLanes[taskID] || !reflect.DeepEqual(now.Tasks[taskID], read.Tasks[taskID]) {
			return nil, err
		}
		version = now.Version
	}
}

// prepareProcess05ProviderSwitch rebinds a governed task to the provider an
// operator reassigned it to, before the task's next lane opens. Automatic
// failover delegates to its own receipt validation. For an operator switch,
// only the operator's latest reassignment of this exact task to this exact
// worker is authority. The new provider's model comes
// from its current verified harness profile, and the task then needs a fresh
// task approval bound to that provider.
func (r *Runtime) prepareProcess05ProviderSwitch(ctx context.Context, s *MarshalService, run marshal.Run, req driver.Request, p05 *execution.ExecutionRun) (*execution.ExecutionRun, error) {
	if run.Process05Bound && run.Process05Parallel && req.Task.Mode == marshal.Governed && taskLaneRework(req.Task) > 0 {
		if p05.Provenance.RepoRoot != "" && p05.Provenance.RepoRoot != r.ProjectRoot() {
			if err := r.requireLifecycleOwner(); err != nil {
				return nil, err
			}
			if p05.PlanID != run.PlanID || p05.PlanVersion != run.PlanVersion || p05.ProjectID != s.CanonicalPlanProjectID() || p05.BaseCommit != run.BaseCommit ||
				filepath.Join(p05.Provenance.RepoRoot, ".git") != run.Repository || !s.Store.DeliveryMoved(ctx, s.ProjectID, run.ApprovalScopeDigest, run.Repository, filepath.Join(r.ProjectRoot(), ".git")) {
				return nil, execution.ErrIsolationCompromised
			}
			moved, err := r.Execution().Engine().RelocateTaskLanes(ctx, p05.RunID, p05.Version, p05.Provenance.RepoRoot)
			if err != nil {
				return nil, err
			}
			p05 = moved
		}
		if err := r.reconcileInterruptedLane(ctx, p05, req.Task); err != nil {
			return nil, err
		}
	}
	// Failover must change the parent before the replacement lane is opened.
	if providerFailoverPending(req.Task) && p05.ParentRunID == "" && run.Process05Parallel {
		return r.prepareProcess05ProviderFailover(ctx, s, run, req, p05)
	}
	task, ok := p05.Tasks[req.Task.PlanTaskID]
	if !ok || providerFailoverPending(req.Task) || !run.Process05Bound || req.Task.Mode != marshal.Governed {
		return p05, nil
	}
	authorize := func(canonical execution.ExecutionRun, current execution.TaskExecution) error {
		if canonical.PlanID != run.PlanID || canonical.PlanVersion != run.PlanVersion || canonical.ProjectID != s.CanonicalPlanProjectID() || canonical.GoalID == "" || current.TaskID != req.Task.PlanTaskID || current.CanonicalTaskID == "" || !sameStrings(current.TargetFiles, req.Task.Files) || !sameStrings(current.Dependencies, req.Task.DependsOn) {
			return errors.New("process 05: provider switch changed canonical plan or task scope")
		}
		return nil
	}
	now := time.Now().UTC()
	if task.AssignedHarness == req.Task.Worker {
		if choice := req.Task.WorkerChoiceFor(req.Task.Worker); choice != nil && choice.ModelArg != "" &&
			(!choice.ByDefault || s.projectSettingsSnapshot(ctx, run.Settings).HasWorkerModelDefault(req.Task.Worker)) {
			return p05, nil
		}
		// The built-in default is nobody's choice: it is moved to like any other.
		// Flexible worker models: the plan's model is a preference. When it
		// is not verified or is limited, the task moves to another verified
		// model of the same provider before its lane opens.
		modelName := req.Model
		usable := modelName != "" && !modelLimited(req.Task.Worker, modelName, now)
		if !usable || modelName == task.AssignedModel || p05.ParentRunID != "" || !run.Process05Parallel || task.State != execution.TaskPending || task.Attempts != 0 {
			return p05, nil
		}
		receipt, err := r.recordFlexibleWorkerChoice(ctx, s, req, task.AssignedHarness, task.AssignedModel, modelName)
		if err != nil {
			return nil, err
		}
		return r.rebindTaskLane(ctx, p05, task.TaskID, func(version int64) (*execution.ExecutionRun, error) {
			return r.Execution().Engine().RebindTaskLaneProviderSwitch(ctx, p05.RunID, version, task.TaskID, task.AssignedHarness, req.Task.Worker, modelName, receipt, authorize)
		})
	}
	decisions, err := s.marshalDecisionsResolved(ctx, req.RunID)
	if err != nil {
		return nil, err
	}
	receiptID := ""
	if receipt, ok := operatorReassignment(decisions, req.Task.PlanTaskID, req.Task.Worker); ok {
		receiptID = receipt.ID
	} else if !flexibleWorkerModels {
		return p05, nil // No operator switch: the harness check refuses the dispatch.
	}
	if s.workerGovernance(ctx, req.Task.Worker).State != constitution.GovernanceVerified {
		return nil, fmt.Errorf("process 05: provider switch to %s requires a current verified harness profile", req.Task.Worker)
	}
	profile, err := r.store.GetHarnessProfile(ctx, marshalHarnessName(req.Task.Worker))
	if err != nil || profile == nil || profile.ProbeEvidenceID == "" || profile.DefaultModel == "" || !profile.IsFresh(now) {
		return nil, fmt.Errorf("process 05: provider switch to %s requires a current verified harness profile", req.Task.Worker)
	}
	modelName := req.Model
	if !providers.ContainsModel(req.Task.Worker, profile.SupportedModels, modelName) {
		return nil, &roleModelError{role: "builder", detail: req.Task.Worker + " " + modelName + ": outside the verified model binding"}
	}
	if err := validatePrivateAGYModel(req.Task.Worker, modelName); err != nil {
		return nil, err
	}
	if receiptID == "" {
		// The Marshal chose this worker itself: in Extreme a worker that
		// differs from the plan is a recorded runtime decision, not a refusal.
		if receiptID, err = r.recordFlexibleWorkerChoice(ctx, s, req, task.AssignedHarness, task.AssignedModel, modelName); err != nil {
			return nil, err
		}
	}
	return r.rebindTaskLane(ctx, p05, task.TaskID, func(version int64) (*execution.ExecutionRun, error) {
		return r.Execution().Engine().RebindTaskLaneProviderSwitch(ctx, p05.RunID, version, task.TaskID, task.AssignedHarness, req.Task.Worker, modelName, receiptID, authorize)
	})
}

// recordFlexibleWorkerChoice records the runtime's own choice of a task's
// worker or model and returns its id as the rebind receipt. It is not a task
// reassignment event, so it never stands in for an operator or failover one.
func (r *Runtime) recordFlexibleWorkerChoice(ctx context.Context, s *MarshalService, req driver.Request, fromWorker, fromModel, toModel string) (string, error) {
	event, err := s.decisionEvent(req.RunID, req.Task.PlanTaskID, events.EventTypePolicyAllowed, map[string]any{
		"decision": "flexible worker model", "previous_worker": fromWorker, "previous_model": fromModel,
		"worker": req.Task.Worker, "model": toModel, "decided_by": "marshal-runtime", "source": "marshal",
	})
	if err != nil {
		return "", err
	}
	if _, err := s.Store.Append(ctx, event); err != nil {
		return "", err
	}
	return event.ID, nil
}

// providerSwitchAssignment reports whether a task's provider and model are its
// lane parent's recorded operator provider switch.
func (r *Runtime) providerSwitchAssignment(ctx context.Context, run execution.ExecutionRun, task execution.TaskExecution) bool {
	parent := run
	if run.ParentRunID != "" {
		var err error
		if parent, err = r.Execution().Engine().GetRun(ctx, run.ParentRunID); err != nil {
			return false
		}
	}
	return parent.PlanID == run.PlanID && parent.PlanVersion == run.PlanVersion && execution.ProviderSwitchAssigns(parent, task)
}

// operatorReassignment returns the task's latest reassignment when the
// operator made it to exactly this worker. A later runtime reassignment of
// the task supersedes it.
func operatorReassignment(decisions []events.Event, taskID, worker string) (events.Event, bool) {
	for i := len(decisions) - 1; i >= 0; i-- {
		if decisions[i].TaskID == taskID && decisions[i].Type == events.EventTypeMarshalTaskReassigned {
			ok := decisions[i].ID != "" && decisions[i].Data["actor"] == "operator" && decisions[i].Data["worker"] == worker
			return decisions[i], ok
		}
	}
	return events.Event{}, false
}

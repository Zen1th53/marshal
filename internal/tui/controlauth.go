package tui

// The adapter from the workspace's canonical handles to the Control authority.
//
// Every method forwards to canonical code and nothing else. Where a canonical
// path does not exist the method returns an explicit error rather than
// improvising one, so an unbound capability surfaces as a refusal in the UI
// instead of as a silent local write.

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"sync"
	"time"

	"github.com/Zen1th53/marshal/internal/adapter/claude"
	"github.com/Zen1th53/marshal/internal/adapter/codex"
	"github.com/Zen1th53/marshal/internal/adapter/providers"
	"github.com/Zen1th53/marshal/internal/app"
	"github.com/Zen1th53/marshal/internal/app/control"
	"github.com/Zen1th53/marshal/internal/auth"
	"github.com/Zen1th53/marshal/internal/authz"
	"github.com/Zen1th53/marshal/internal/cloud"
	"github.com/Zen1th53/marshal/internal/execution"
	"github.com/Zen1th53/marshal/internal/model"
	"github.com/Zen1th53/marshal/internal/optimization"
	"github.com/Zen1th53/marshal/internal/plan"
	"github.com/Zen1th53/marshal/internal/projectid"
	"github.com/Zen1th53/marshal/internal/resources"
	"github.com/Zen1th53/marshal/internal/store"
	"github.com/Zen1th53/marshal/internal/verification"
	"github.com/google/uuid"
)

// runtimeControlAuthority binds Control to the canonical runtime.
type runtimeControlAuthority struct {
	mutationClient  control.Client
	runtime         *app.Runtime
	store           *store.Store
	localControl    *app.LocalControl
	localControlErr error
	// gate is the canonical ULTRA authority. It is read live rather than
	// captured, because the Cloud handshake completes after the workspace is
	// built.
	gate func() *cloud.Gate
	// requestULTRA asks the Cloud for an entitlement through the canonical
	// client. It is a function so the workspace supplies its own wiring.
	requestULTRA func(ctx context.Context) error
	sessionID    string
	// projectID is the canonical project identity the plan and execution
	// services are keyed by.
	projectID projectid.ID
	// currentRun remembers the run this session started, so subsequent
	// actions act on it. It is a correlation, not a cache of run state.
	mu         sync.Mutex
	currentRun string

	// The workspace owns the two mode preferences, per the frozen specs.
	// They are functions rather than a pointer so the adapter reaches the
	// live workspace state under its own lock.
	setMode       func(mode string) error
	mode          func() string
	setPreference func(enabled bool) error
	preference    func() bool
	requestExit   func() error
	exitRequested func() bool
	// replaceRuntime updates the workspace after a stopped-runtime restore.
	// It does not perform the restore; it only swaps in the canonical runtime
	// that app.Open produced after store.RestoreDatabase succeeded.
	replaceRuntime func(*app.Runtime)
}

var errNoRuntime = control.ErrNoRuntime

func (a *runtimeControlAuthority) execution() (*app.ExecutionService, error) {
	if a == nil || a.runtime == nil {
		return nil, errNoRuntime
	}
	service := a.runtime.Execution()
	if service == nil {
		return nil, errors.New("the execution service is unavailable in this runtime")
	}
	return service, nil
}

func (a *runtimeControlAuthority) StartRun(ctx context.Context, sessionID string, target Target) (execution.ExecutionRun, error) {
	service, err := a.execution()
	if err != nil {
		return execution.ExecutionRun{}, err
	}
	run, err := service.StartRunBound(ctx, sessionID, a.projectID,
		target.ID, target.Revision, target.Digest)
	if err != nil {
		return execution.ExecutionRun{}, err
	}
	if run == nil {
		return execution.ExecutionRun{}, errors.New("the execution service returned no run")
	}
	a.mu.Lock()
	a.currentRun = run.RunID
	a.mu.Unlock()
	return *run, nil
}

func (a *runtimeControlAuthority) ExecuteRun(ctx context.Context, runID string, expectedVersion int64) (execution.ExecutionRun, error) {
	service, err := a.execution()
	if err != nil {
		return execution.ExecutionRun{}, err
	}
	run, err := service.ExecuteRunBound(ctx, runID, expectedVersion)
	if err != nil {
		return execution.ExecutionRun{}, err
	}
	if run == nil {
		return execution.ExecutionRun{}, errors.New("the execution service returned no run")
	}
	return *run, nil
}

func (a *runtimeControlAuthority) GetRun(ctx context.Context, runID string) (execution.ExecutionRun, error) {
	s, err := a.queryReads().client.Snapshot(ctx, control.AuthorityGetRun{Scope: a.queryScope(), RunID: runID})
	return s.AuthorityGetRun, err
}

func (a *runtimeControlAuthority) CurrentRunID(ctx context.Context) (string, error) {
	s, err := a.queryReads().client.Snapshot(ctx, control.AuthorityCurrentRunID{Scope: a.queryScope()})
	return s.AuthorityCurrentRunID, err
}

func (a *runtimeControlAuthority) ClaimTask(ctx context.Context, taskID, agentID string, expectedRevision int64) error {
	if a.runtime == nil {
		return errNoRuntime
	}
	_, err := a.runtime.Claim(ctx, app.ClaimRequest{
		TaskID:           taskID,
		AgentID:          agentID,
		ExpectedRevision: expectedRevision,
	})
	return err
}

func (a *runtimeControlAuthority) ReleaseTask(ctx context.Context, taskID string, expectedRevision int64, reason string) error {
	if a.runtime == nil {
		return errNoRuntime
	}
	// The runtime resolves the active lease and its expected revision itself.
	// Resolving them here as well would be a second lookup that could disagree
	// with the one the store actually checks.
	return a.runtime.Release(ctx, app.ReleaseRequest{
		TaskID:           taskID,
		BlockedReason:    reason,
		ExpectedRevision: expectedRevision,
		EnforceRevision:  true,
	})
}

func (a *runtimeControlAuthority) CancelTask(ctx context.Context, taskID string, expectedRevision int64) error {
	if a.runtime == nil {
		return errNoRuntime
	}
	return a.runtime.CancelTaskExpected(ctx, taskID, expectedRevision)
}

func (a *runtimeControlAuthority) Task(ctx context.Context, taskID string) (model.Task, error) {
	s, err := a.queryReads().client.Snapshot(ctx, control.AuthorityTask{Scope: a.queryScope(), TaskID: taskID})
	return s.AuthorityTask, err
}

// PendingApprovals lists approvals awaiting a decision.
//
// The approval manager exposes no listing, so the queue is read from the runs
// themselves: an ExecutionRun carries the approvals raised during it. Reading
// the run rather than the manager's private map also means the queue reflects
// durable state rather than one process's memory.
func (a *runtimeControlAuthority) PendingApprovals(ctx context.Context) ([]*execution.RuntimeApproval, error) {
	s, err := a.queryReads().client.Snapshot(ctx, control.AuthorityPendingApprovals{Scope: a.queryScope()})
	return s.AuthorityPendingApprovals, err
}

// ResolvedApprovals returns the same session-scoped records after a decision,
// including canonical Goal and Plan lifecycle decisions.
func (a *runtimeControlAuthority) ResolvedApprovals(ctx context.Context) ([]*execution.RuntimeApproval, error) {
	s, err := a.queryReads().client.Snapshot(ctx, control.AuthorityResolvedApprovals{Scope: a.queryScope()})
	return s.AuthorityResolvedApprovals, err
}

func (a *runtimeControlAuthority) Approval(ctx context.Context, approvalID string) (*execution.RuntimeApproval, error) {
	s, err := a.queryReads().client.Snapshot(ctx, control.AuthorityApproval{Scope: a.queryScope(), ApprovalID: approvalID})
	return s.AuthorityApproval, err
}

// DecideApproval records a decision through the canonical execution service.
//
// The service delegates to the approval manager, which enforces expiry, the
// one-shot transition and the digest binding. Nothing here decides anything.
func (a *runtimeControlAuthority) DecideApproval(ctx context.Context, approvalID string, approve bool, approver, rationale string) error {
	current, err := a.Approval(ctx, approvalID)
	if err != nil {
		return err
	}
	return a.DecideApprovalTarget(ctx, approvalTarget(current), approve, rationale)
}

func (a *runtimeControlAuthority) DecideApprovalTarget(ctx context.Context, target Target, approve bool, rationale string) error {
	approvalID := target.ID
	current, err := a.Approval(ctx, approvalID)
	if err != nil {
		return err
	}
	if approvalDigest(current) != target.Digest || current.PlanVersion != target.Revision {
		return ErrStaleTarget
	}

	if a.localControlErr != nil {
		return a.localControlErr
	}
	if a.localControl == nil || a.runtime == nil {
		return authz.ErrDenied
	}
	id := approvalID
	if strings.HasPrefix(id, "goal-confirm:") {
		_, err := a.CurrentGoal(ctx)
		if err != nil {
			return err
		}
		id = fmt.Sprintf("goal:%s@%d", strings.TrimPrefix(id, "goal-confirm:"), target.Revision)
	} else if strings.HasPrefix(id, "plan-approve:") {
		_, err := a.queryReads().ExecutionPlan(ctx, control.ExecutionPlan{ProjectID: a.projectID})
		if err != nil {
			return err
		}
		id = fmt.Sprintf("plan:%s@%d", strings.TrimPrefix(id, "plan-approve:"), target.Revision)
	} else {
		id = "execution:" + id
	}
	record, err := a.runtime.ResolveDecision(ctx, a.sessionID, id)
	if err != nil {
		return err
	}
	_, err = a.submitApprovalDecision(a.localControl.Context(ctx), app.ApprovalDecision{Envelope: app.CommandEnvelope{ProjectID: a.runtime.ProjectIdentity(), SessionID: a.sessionID, TargetID: record.ID, ExpectedVersion: record.Version, IdempotencyKey: uuid.NewString()}, Digest: record.Digest, Approve: approve, Reason: rationale})
	return err
}

func goalApprovalRecord(goal model.GoalContract) *execution.RuntimeApproval {
	raw, _ := json.Marshal(goal)
	actionDigest := execution.ComputeActionDigest("GOAL_CONFIRM", goal.ID, "", string(raw))
	stateDigest := execution.ComputeStateDigest(fmt.Sprintf("%s:%d", goal.Confirmation, goal.Revision))
	status := execution.ApprovalRequested
	if goal.Confirmation == model.ConfirmationApproved || goal.Confirmation == model.ConfirmationDelegated {
		status = execution.ApprovalApproved
	} else if goal.Confirmation == model.ConfirmationCancelled {
		status = execution.ApprovalDenied
	}
	return &execution.RuntimeApproval{
		ApprovalID: "goal-confirm:" + goal.ID,
		PlanID:     goal.ID, PlanVersion: goal.Revision, OperationType: "GOAL_CONFIRM",
		TargetResource: goal.ID, RiskLevel: goal.Risk, Scope: strings.Join(goal.Scope, ", "),
		ActionDigest: actionDigest, StateDigest: stateDigest, Status: status,
		CreatedAt: goal.UpdatedAt,
	}
}

func (a *runtimeControlAuthority) plans() (*app.PlanService, error) {
	if a == nil || a.runtime == nil {
		return nil, errNoRuntime
	}
	service := a.runtime.Plans()
	if service == nil {
		return nil, errors.New("the plan service is unavailable in this runtime")
	}
	return service, nil
}

func (a *runtimeControlAuthority) ApprovePlan(ctx context.Context) (PlanState, error) {
	service, err := a.plans()
	if err != nil {
		return PlanState{}, err
	}
	approved, err := service.Approve(ctx, a.projectID)
	if err != nil {
		return PlanState{}, err
	}
	return planState(approved), nil
}

func (a *runtimeControlAuthority) CancelPlan(ctx context.Context, expectedVersion int64) (PlanState, error) {
	service, err := a.plans()
	if err != nil {
		return PlanState{}, err
	}
	cancelled, err := service.CancelVersion(ctx, a.projectID, expectedVersion)
	if err != nil {
		return PlanState{}, err
	}
	return planState(cancelled), nil
}

func (a *runtimeControlAuthority) CurrentPlan(ctx context.Context) (PlanState, error) {
	s, err := a.queryReads().client.Snapshot(ctx, control.AuthorityCurrentPlan{Scope: a.queryScope()})
	return s.AuthorityCurrentPlan, err
}

// planState converts a canonical plan into the position Control binds to.
//
// Version is the plan's own CAS revision, which is what a revision-checked
// mutation must carry.
func planState(p plan.ExecutionPlan) PlanState {
	return PlanState{
		PlanID:  p.ID,
		Version: p.Version,
		Status:  string(p.State),
		// The goal binding is the plan's content identity. Both digests are
		// carried because either moving stales the plan: the request digest
		// covers the goal text, the constraint digest covers the hard
		// constraints, and a constraint added at the same revision would
		// otherwise be invisible here.
		Digest: fmt.Sprintf("%s/%s", p.Goal.RequestDigest, p.Goal.ConstraintDigest),
	}
}

func (a *runtimeControlAuthority) CurrentGoal(ctx context.Context) (model.GoalContract, error) {
	if a.store == nil {
		return model.GoalContract{}, errors.New("no store is attached")
	}
	return a.queryReads().ActiveGoal(ctx, control.ActiveGoal{SessionID: a.sessionID})
}

func (a *runtimeControlAuthority) BudgetConsumed(ctx context.Context, goalID string, revision int64) (model.ConsumedBudget, error) {
	if a.store == nil {
		return model.ConsumedBudget{}, errors.New("no store is attached")
	}
	consumed, err := a.queryReads().Budget(ctx, control.Budget{SessionID: a.sessionID, GoalID: goalID, Revision: revision})
	if err != nil {
		return model.ConsumedBudget{}, err
	}
	if consumed == nil {
		return model.ConsumedBudget{}, errors.New("no budget consumption is recorded yet")
	}
	return *consumed, nil
}

func (a *runtimeControlAuthority) GoalTermination(ctx context.Context, goalID string, revision int64) (model.GoalTermination, error) {
	if a.store == nil {
		return model.GoalTermination{}, errors.New("no store is attached")
	}
	term, err := a.queryReads().GoalTermination(ctx, control.GoalTermination{SessionID: a.sessionID, GoalID: goalID, Revision: revision})
	if err != nil {
		return model.GoalTermination{}, err
	}
	if term == nil {
		return model.GoalTermination{}, errors.New("no terminal state is recorded")
	}
	return *term, nil
}

func (a *runtimeControlAuthority) CreateCheckpoint(ctx context.Context, runID, taskID, reason string) (execution.CheckpointRecord, error) {
	service, err := a.execution()
	if err != nil {
		return execution.CheckpointRecord{}, err
	}
	return service.CreateCheckpoint(ctx, runID, taskID, reason)
}

func (a *runtimeControlAuthority) Checkpoint(ctx context.Context, checkpointID string) (execution.CheckpointRecord, error) {
	s, err := a.queryReads().client.Snapshot(ctx, control.AuthorityCheckpoint{Scope: a.queryScope(), CheckpointID: checkpointID})
	return s.AuthorityCheckpoint, err
}

// Checkpoints lists the durable checkpoints of this session's runs.
func (a *runtimeControlAuthority) Checkpoints(ctx context.Context) ([]execution.CheckpointRecord, error) {
	s, err := a.queryReads().client.Snapshot(ctx, control.AuthorityCheckpoints{Scope: a.queryScope()})
	return s.AuthorityCheckpoints, err
}

func (a *runtimeControlAuthority) Rollback(ctx context.Context, checkpointID string) (execution.CheckpointRecord, error) {
	service, err := a.execution()
	if err != nil {
		return execution.CheckpointRecord{}, err
	}
	return service.Rollback(ctx, checkpointID)
}

func (a *runtimeControlAuthority) ActiveCanaries(ctx context.Context) ([]optimization.Canary, error) {
	s, err := a.queryReads().client.Snapshot(ctx, control.AuthorityActiveCanaries{Scope: a.queryScope()})
	return s.AuthorityActiveCanaries, err
}

func (a *runtimeControlAuthority) Canary(ctx context.Context, canaryID string) (optimization.Canary, error) {
	s, err := a.queryReads().client.Snapshot(ctx, control.AuthorityCanary{Scope: a.queryScope(), CanaryID: canaryID})
	return s.AuthorityCanary, err
}

func (a *runtimeControlAuthority) RollbackCanary(ctx context.Context, canaryID, reason string) (optimization.Canary, error) {
	if a.runtime == nil || a.runtime.Optimization() == nil {
		return optimization.Canary{}, errNoRuntime
	}
	return a.runtime.Optimization().Rollback(ctx, canaryID, reason)
}

// ApproveGoal records Process 03 confirmation through the canonical boundary.
//
// Runtime.ApproveGoal checks the expected revision itself and writes a new
// CAS-guarded revision, so the whole transition happens inside Process 03's
// own service rather than being assembled here.
func (a *runtimeControlAuthority) ApproveGoal(ctx context.Context, sessionID string, expectedRevision int64) (model.GoalContract, error) {
	if a.runtime == nil {
		return model.GoalContract{}, errNoRuntime
	}
	return a.runtime.ApproveGoal(ctx, sessionID, expectedRevision)
}

// ReviseGoal forwards the reviewed envelope with the workspace-owned
// identity. Neither the command text nor the request supplies a principal.
func (a *runtimeControlAuthority) ReviseGoal(ctx context.Context, envelope app.CommandEnvelope, interpretation, reason string) (model.GoalContract, error) {
	if a.runtime == nil {
		return model.GoalContract{}, errNoRuntime
	}
	if a.localControlErr != nil {
		return model.GoalContract{}, a.localControlErr
	}
	return a.runtime.CommandReviseGoal(a.localControl.Context(ctx), envelope, interpretation, reason)
}

// CreatePlan builds a Process 04 plan from the confirmed goal.
func (a *runtimeControlAuthority) CreatePlan(ctx context.Context, sessionID string) (PlanState, error) {
	service, err := a.plans()
	if err != nil {
		return PlanState{}, err
	}
	created, err := service.Create(ctx, app.CreatePlanRequest{
		SessionID: sessionID,
		ProjectID: a.projectID,
	})
	if err != nil {
		return PlanState{}, err
	}
	return planState(created), nil
}

// RegisterAgent adds an agent through the canonical runtime.
func (a *runtimeControlAuthority) RegisterAgent(ctx context.Context, name, role string) (model.Agent, error) {
	if a.runtime == nil {
		return model.Agent{}, errNoRuntime
	}
	return a.runtime.RegisterAgent(ctx, app.RegisterAgentRequest{
		Name: name, Role: model.Role(role),
	})
}

// ImportTasks imports a task set through the canonical runtime.
func (a *runtimeControlAuthority) ImportTasks(ctx context.Context, tasks []model.Task) (int, error) {
	if a.runtime == nil {
		return 0, errNoRuntime
	}
	result, err := a.runtime.ImportTasks(ctx, tasks)
	if err != nil {
		return 0, err
	}
	return result.Added, nil
}

// SetAutonomyMode records the session's autonomy preference.
//
// The frozen spec names tui.Workspace as the canonical owner of this
// preference, so it is written there — the same field the prompt and the
// status line read, which is what makes the change observable.
func (a *runtimeControlAuthority) SetAutonomyMode(ctx context.Context, mode string) error {
	if a.setMode == nil {
		return errors.New("no workspace is attached to record the autonomy mode")
	}
	return a.setMode(mode)
}

func (a *runtimeControlAuthority) AutonomyMode(ctx context.Context) (string, error) {
	if a.mode == nil {
		return "", errors.New("no workspace is attached to read the autonomy mode")
	}
	return a.mode(), nil
}

// SetULTRAExecutionPreference records the preference on the workspace.
//
// It is not an authority: the gate decides entitlement, and this flag changes
// nothing without one.
func (a *runtimeControlAuthority) SetULTRAExecutionPreference(ctx context.Context, enabled bool) error {
	if a.setPreference == nil {
		return errors.New("no workspace is attached to record the preference")
	}
	return a.setPreference(enabled)
}

func (a *runtimeControlAuthority) ULTRAExecutionPreference(ctx context.Context) (bool, error) {
	if a.preference == nil {
		return false, errors.New("no workspace is attached to read the preference")
	}
	return a.preference(), nil
}

// RequestULTRA asks the Community Cloud through the canonical client.
//
// There is deliberately no local fallback: if no requester is wired, this
// refuses rather than pretending an entitlement was granted.
func (a *runtimeControlAuthority) RequestULTRA(ctx context.Context) error {
	if a.requestULTRA == nil {
		return errors.New(
			"no Community Cloud client is configured for this installation, so no " +
				"entitlement can be requested")
	}
	return a.requestULTRA(ctx)
}

// ULTRAEntitled asks the canonical gate. A nil gate answers no.
func (a *runtimeControlAuthority) ULTRAEntitled() bool {
	if a == nil || a.gate == nil {
		return false
	}
	gate := a.gate()
	if gate == nil {
		return false
	}
	return gate.Entitled()
}

func (a *runtimeControlAuthority) Plan(ctx context.Context) (PlanState, error) {
	return a.CurrentPlan(ctx)
}

func (a *runtimeControlAuthority) ExecutionPlan(ctx context.Context) (plan.ExecutionPlan, error) {
	s, err := a.queryReads().client.Snapshot(ctx, control.AuthorityExecutionPlan{Scope: a.queryScope()})
	return s.AuthorityExecutionPlan, err
}

func (a *runtimeControlAuthority) Runs(ctx context.Context) ([]execution.ExecutionRun, error) {
	if a == nil || a.runtime == nil || a.runtime.Execution() == nil {
		return nil, errNoRuntime
	}
	return a.queryReads().ExecutionRuns(ctx, control.ExecutionRuns{})
}

func (a *runtimeControlAuthority) ActiveLease(ctx context.Context, taskID string) (model.ActiveLease, error) {
	if a == nil || a.store == nil {
		return model.ActiveLease{}, errors.New("no store is attached")
	}
	return a.queryReads().ActiveLease(ctx, control.ActiveLease{TaskID: taskID})
}

func (a *runtimeControlAuthority) Tasks(ctx context.Context) ([]model.Task, error) {
	if a.runtime == nil {
		return nil, errNoRuntime
	}
	return a.queryReads().Tasks(ctx, control.Tasks{})
}

func (a *runtimeControlAuthority) Agents(ctx context.Context) ([]model.Agent, error) {
	if a.runtime == nil {
		return nil, errNoRuntime
	}
	return a.queryReads().Agents(ctx, control.Agents{})
}

func (a *runtimeControlAuthority) Artifacts(ctx context.Context) ([]model.Artifact, error) {
	if a.runtime == nil {
		return nil, errNoRuntime
	}
	return a.queryReads().Artifacts(ctx, control.Artifacts{})
}

func (a *runtimeControlAuthority) Events(ctx context.Context) ([]model.Event, error) {
	if a.runtime == nil {
		return nil, errNoRuntime
	}
	return a.queryReads().Events(ctx, control.Events{})
}

// --- Verify: Process 06 ---

func (a *runtimeControlAuthority) verification() (*app.VerificationService, error) {
	if a == nil || a.runtime == nil {
		return nil, errNoRuntime
	}
	service := a.runtime.Verification()
	if service == nil {
		return nil, errors.New("the verification service is unavailable in this runtime")
	}
	return service, nil
}

// StartVerification opens a Process 06 session bound to the run.
//
// StartForRun binds the session to the run's own goal and plan inside the
// canonical service, so the binding cannot be assembled incorrectly here.
func (a *runtimeControlAuthority) StartVerification(ctx context.Context, runID string) (verification.Session, error) {
	service, err := a.verification()
	if err != nil {
		return verification.Session{}, err
	}
	return service.StartForRun(ctx, runID, verification.Session{})
}

func (a *runtimeControlAuthority) EvaluateVerification(ctx context.Context, sessionID string) (verification.Session, error) {
	service, err := a.verification()
	if err != nil {
		return verification.Session{}, err
	}
	return service.Evaluate(ctx, sessionID)
}

func (a *runtimeControlAuthority) Verification(ctx context.Context, sessionID string) (verification.Session, error) {
	s, err := a.queryReads().client.Snapshot(ctx, control.AuthorityVerification{Scope: a.queryScope(), SessionID: sessionID})
	return s.AuthorityVerification, err
}

// CurrentVerification reads the session for this workspace's run, for the
// Verify section's reads.
func (a *runtimeControlAuthority) CurrentVerification(ctx context.Context) (verification.Session, error) {
	s, err := a.queryReads().client.Snapshot(ctx, control.AuthorityCurrentVerification{Scope: a.queryScope()})
	return s.AuthorityCurrentVerification, err
}

// Attestation reads the completion attestation, if one exists.
func (a *runtimeControlAuthority) Attestation(ctx context.Context, sessionID string) (verification.CompletionAttestation, error) {
	s, err := a.queryReads().client.Snapshot(ctx, control.AuthorityAttestation{Scope: a.queryScope(), SessionID: sessionID})
	return s.AuthorityAttestation, err
}

// --- Work boundaries agy identified as existing ---

// HandoffPlan hands the approved plan to Process 05 through Process 04's own
// boundary, which is the operation the frozen spec names for the plan handoff.
func (a *runtimeControlAuthority) HandoffPlan(ctx context.Context, sessionID string) (PlanHandoff, error) {
	service, err := a.plans()
	if err != nil {
		return PlanHandoff{}, err
	}
	handoff, err := service.Handoff(ctx, sessionID, a.projectID)
	if err != nil {
		return PlanHandoff{}, err
	}
	// The handoff has no id of its own; it is identified by the plan and
	// version it carries, which is what a later reader would look up.
	return PlanHandoff{
		ID:         fmt.Sprintf("%s@v%d", handoff.PlanID, handoff.PlanVersion),
		PlanID:     handoff.PlanID,
		Version:    handoff.PlanVersion,
		Digest:     fmt.Sprintf("%s/%s", handoff.Goal.RequestDigest, handoff.Goal.ConstraintDigest),
		EvidenceID: handoff.EvidenceID,
	}, nil
}

// PlanTasks reads the tasks the current plan defines.
func (a *runtimeControlAuthority) PlanTasks(ctx context.Context) ([]model.Task, error) {
	s, err := a.queryReads().client.Snapshot(ctx, control.AuthorityPlanTasks{Scope: a.queryScope()})
	return s.AuthorityPlanTasks, err
}

// GCWorktrees collects eligible worktrees, or counts them on a dry run.
func (a *runtimeControlAuthority) GCWorktrees(ctx context.Context, dryRun bool) (int, error) {
	if a.runtime == nil {
		return 0, errNoRuntime
	}
	result, err := a.runtime.GCWorktrees(ctx, dryRun, 0)
	if err != nil {
		return 0, err
	}
	return len(result.CleanedPaths), nil
}

// --- Memory: Process 07 ---

func (a *runtimeControlAuthority) memory() (*app.MemoryService, error) {
	if a == nil || a.runtime == nil {
		return nil, errNoRuntime
	}
	// Control admission is keyed by the canonical project binding. Memory's
	// data rows remain keyed by the runtime's local project ID; translating an
	// arbitrary caller-supplied identity would turn this into a cross-project
	// reader, so validate the binding before reaching any data API.
	if a.projectID == "" || string(a.projectID) != a.runtime.ProjectIdentity() || a.runtime.ProjectID() == "" {
		return nil, authz.ErrDenied
	}
	service := a.runtime.Memory()
	if service == nil {
		return nil, errors.New("the memory service is unavailable in this runtime")
	}
	return service, nil
}

func (a *runtimeControlAuthority) RebuildMemoryProjections(ctx context.Context) error {
	service, err := a.memory()
	if err != nil {
		return err
	}
	return service.RebuildProjections(ctx, a.runtime.ProjectID())
}

func (a *runtimeControlAuthority) InvalidateMemory(ctx context.Context, memoryID, scopeID string) error {
	service, err := a.memory()
	if err != nil {
		return err
	}
	return service.InvalidateRecord(ctx, a.runtime.ProjectID(), memoryID, scopeID)
}

func (a *runtimeControlAuthority) MemoryRecord(ctx context.Context, memoryID string) (model.MemoryRecordV2, error) {
	s, err := a.queryReads().client.Snapshot(ctx, control.AuthorityMemoryRecord{Scope: a.queryScope(), MemoryID: memoryID})
	return s.AuthorityMemoryRecord, err
}

// RecallRecent lists recent records.
func (a *runtimeControlAuthority) RecallRecent(ctx context.Context, limit int) ([]model.MemoryRecordV2, error) {
	s, err := a.queryReads().client.Snapshot(ctx, control.AuthorityRecallRecent{Scope: a.queryScope(), Limit: limit})
	return s.AuthorityRecallRecent, err
}

func (a *runtimeControlAuthority) memoryPrincipal() authz.Principal {
	return authz.Principal{
		ID: a.sessionID,
		// The session is an operator principal, not a synthetic role name.
		// Authorities remain explicit; the TUI does not grant itself any.
		Role: authz.Role{Name: "orchestrator", Authorities: []authz.Authority{authz.AuthorityTaskPlan}},
	}
}

func (a *runtimeControlAuthority) Remember(ctx context.Context, title, body string) (model.MemoryRecordV2, error) {
	if a == nil || a.runtime == nil || a.localControl == nil {
		return model.MemoryRecordV2{}, errors.New("authenticated local operator required")
	}
	if _, err := a.memory(); err != nil {
		return model.MemoryRecordV2{}, err
	}
	return a.runtime.CommandRemember(a.localControl.Context(ctx), app.RememberRequest{
		ProjectID: a.runtime.ProjectID(), ScopeID: a.runtime.ProjectID(),
		Title: title, Body: body, Kind: model.MemoryKindSemantic,
	})
}

func (a *runtimeControlAuthority) CaptureOutcome(ctx context.Context, taskID, status, failureReason string) (model.MemoryRecordV2, error) {
	service, err := a.memory()
	if err != nil {
		return model.MemoryRecordV2{}, err
	}
	runID, err := a.CurrentRunID(ctx)
	if err != nil {
		return model.MemoryRecordV2{}, err
	}
	if runID == "" {
		return model.MemoryRecordV2{}, errors.New("no current Process 05 run")
	}
	run, err := a.GetRun(ctx, runID)
	if err != nil {
		return model.MemoryRecordV2{}, err
	}
	runTask, ok := run.Tasks[taskID]
	if !ok {
		return model.MemoryRecordV2{}, fmt.Errorf("task %s is not part of run %s", taskID, runID)
	}
	task, err := a.Task(ctx, taskID)
	if err != nil {
		return model.MemoryRecordV2{}, err
	}
	return service.CaptureOutcome(ctx, app.OutcomeCaptureRequest{
		ProjectID: a.runtime.ProjectID(), TaskID: taskID, TaskTitle: task.Title,
		RunID: runID, SessionID: a.sessionID, AgentID: runTask.AssignedAgent,
		Provider: runTask.AssignedHarness, Status: status,
		HeadCommit: "", WorktreeID: runTask.WorktreePath,
		EvidenceIDs:   append([]string(nil), runTask.CollectedEvidence...),
		FilesChanged:  append([]string(nil), runTask.TargetFiles...),
		FailureReason: failureReason,
	})
}

// --- Security ---

func (a *runtimeControlAuthority) RevokeGrant(ctx context.Context, bindingID string) error {
	if a.store == nil {
		return errors.New("no store is attached")
	}
	// The store records the revocation rather than deleting the row, so the
	// audit trail of who held what survives the withdrawal.
	return a.store.RevokeRoleBinding(ctx, bindingID, time.Now().UTC())
}

func (a *runtimeControlAuthority) Grant(ctx context.Context, bindingID string) (authz.RoleBinding, error) {
	if a.store == nil {
		return authz.RoleBinding{}, errors.New("no store is attached")
	}
	return a.queryReads().Grant(ctx, control.Grant{ID: bindingID})
}

// --- System reads ---

// RuntimeStatus adapts app.Status to the deliberately small System reader
// shape.  It is a read only projection; it does not manufacture health from a
// successful method call.
func (a *runtimeControlAuthority) RuntimeStatus(ctx context.Context) (RuntimeStatus, error) {
	s, err := a.queryReads().client.Snapshot(ctx, control.AuthorityRuntimeStatus{Scope: a.queryScope()})
	return s.AuthorityRuntimeStatus, err
}

func (a *runtimeControlAuthority) RuntimeInstanceID() string {
	if a == nil || a.runtime == nil {
		return ""
	}
	return a.runtime.InstanceID()
}

func (a *runtimeControlAuthority) StoreSchemaVersion(ctx context.Context) (int, error) {
	if a == nil || a.store == nil {
		return 0, errors.New("no store is attached")
	}
	return a.queryReads().SchemaVersion(ctx, control.SchemaVersion{})
}

func (a *runtimeControlAuthority) StoreIntegrity(ctx context.Context) error {
	if a == nil || a.store == nil {
		return errors.New("no store is attached")
	}
	ctx, cancel := context.WithTimeout(ctx, store.DiagnosticTimeout)
	defer cancel()
	_, err := a.queryReads().client.Snapshot(ctx, control.Integrity{})
	return err
}

func (a *runtimeControlAuthority) StoreQuickCheck(ctx context.Context) error {
	if a == nil || a.store == nil {
		return errors.New("no store is attached")
	}
	_, err := a.queryReads().client.Snapshot(ctx, control.QuickCheck{})
	return err
}

func (a *runtimeControlAuthority) ObjectCount(ctx context.Context, table string) (int, error) {
	if a == nil || a.store == nil {
		return 0, errors.New("no store is attached")
	}
	return a.queryReads().ObjectCount(ctx, control.ObjectCount{Table: table})
}

func (a *runtimeControlAuthority) CollectResources(ctx context.Context) (resources.Snapshot, error) {
	s, err := a.queryReads().client.Snapshot(ctx, control.AuthorityCollectResources{Scope: a.queryScope()})
	return s.AuthorityCollectResources, err
}

func (a *runtimeControlAuthority) TokenMetadata(ctx context.Context) ([]auth.TokenRecord, error) {
	s, err := a.queryReads().client.Snapshot(ctx, control.AuthorityTokenMetadata{Scope: a.queryScope()})
	return s.AuthorityTokenMetadata, err
}

func (a *runtimeControlAuthority) CreateAccessToken(ctx context.Context, name string, kind auth.PrincipalKind, capabilities []string, idempotencyKey string) (string, auth.TokenRecord, bool, error) {
	if a.runtime == nil {
		return "", auth.TokenRecord{}, false, errNoRuntime
	}
	result, err := a.runtime.CreateAccessToken(ctx, app.TokenCreateRequest{
		Name: name, Kind: kind, Capabilities: capabilities, IdempotencyKey: idempotencyKey,
	})
	return result.Plaintext, result.Record, result.Created, err
}

func (a *runtimeControlAuthority) RevokeAccessToken(ctx context.Context, id string) error {
	if a.runtime == nil {
		return errNoRuntime
	}
	return a.runtime.RevokeAccessToken(ctx, id)
}

func (a *runtimeControlAuthority) RequestWorkspaceExit(context.Context) error {
	if a == nil || a.requestExit == nil {
		return errors.New("workspace exit boundary is unavailable")
	}
	return a.requestExit()
}

func (a *runtimeControlAuthority) WorkspaceExitRequested() bool {
	return a != nil && a.exitRequested != nil && a.exitRequested()
}

// --- System ---

// BackupState writes a durable backup through the canonical runtime.
//
// The output path is left to the runtime, which chooses one inside its own
// directory. Passing a path from here would put the runtime's layout into the
// TUI and risk disclosing it on screen.
func (a *runtimeControlAuthority) BackupState(ctx context.Context) (BackupProof, error) {
	if a.runtime == nil {
		return BackupProof{}, errNoRuntime
	}
	metadata, err := a.runtime.BackupState(ctx, "")
	if err != nil {
		return BackupProof{}, err
	}
	return BackupProof{
		Digest:        metadata.DatabaseSHA256,
		SchemaVersion: metadata.SchemaVersion,
		CreatedAt:     metadata.CreatedAt,
	}, nil
}

// VerifyStateBackup verifies the operator-selected backup against this exact
// project before Control shows a destructive confirmation. The host path stays
// within this authority and is never placed in a screen snapshot.
func (a *runtimeControlAuthority) VerifyStateBackup(ctx context.Context, backupPath string) (BackupProof, error) {
	s, e := a.queryReads().client.Snapshot(ctx, control.AuthorityVerifyStateBackup{Scope: a.queryScope(), BackupPath: backupPath})
	return s.AuthorityVerifyStateBackup, e
}

// RestoreState closes the live runtime before replacing its database, invokes
// the canonical restore operation, then reopens the runtime. Restoring over an
// open SQLite handle would leave the UI reading an unlinked old database, so
// the stopped-runtime boundary is part of the authority rather than a UI
// convention.
func (a *runtimeControlAuthority) RestoreState(ctx context.Context, backupPath string, expected BackupProof) (BackupProof, error) {
	if a == nil || a.runtime == nil {
		return BackupProof{}, errNoRuntime
	}
	if a.projectID == "" {
		return BackupProof{}, errors.New("restore requires a canonical project identity")
	}
	verified, err := a.VerifyStateBackup(ctx, backupPath)
	if err != nil {
		return BackupProof{}, err
	}
	// The second verification is not merely an integrity check. It must still
	// be the exact backup whose digest and schema the destructive confirmation
	// displayed. Otherwise a path swap between confirmation and submit could
	// restore a different, perfectly valid database.
	if expected.Digest == "" || expected.SchemaVersion <= 0 ||
		verified.Digest != expected.Digest || verified.SchemaVersion != expected.SchemaVersion {
		return BackupProof{}, fmt.Errorf("%w: selected backup no longer matches the confirmed digest/schema", ErrStaleTarget)
	}
	row, err := a.runtime.Store().Project(ctx)
	if err != nil {
		return BackupProof{}, err
	}
	// The coordinated restore backs up the current state, refuses while any
	// process holds the database, and checks the restored file's digest.
	result, err := app.CoordinatedRestore(ctx, a.runtime, backupPath, row.ID, verified.Digest)
	if result.Runtime != nil && a.replaceRuntime != nil {
		a.replaceRuntime(result.Runtime)
	}
	if err != nil {
		return BackupProof{}, err
	}
	reopened := result.Runtime
	// Re-verify after reopening so success means the durable replacement is
	// both valid and readable through the new canonical runtime.
	schema, err := reopened.Store().SchemaVersion(ctx)
	if err != nil {
		return BackupProof{}, fmt.Errorf("read reopened runtime schema: %w", err)
	}
	metadata, err := app.VerifyStateBackup(ctx, backupPath, row.ID, schema)
	if err != nil {
		return BackupProof{}, fmt.Errorf("verify restored runtime: %w", err)
	}
	proof := BackupProof{Digest: metadata.DatabaseSHA256, SchemaVersion: metadata.SchemaVersion, CreatedAt: metadata.CreatedAt}
	if proof.Digest != verified.Digest || proof.SchemaVersion != verified.SchemaVersion {
		return BackupProof{}, errors.New("restored backup proof changed during restore")
	}
	return proof, nil
}

// GCArtifacts collects eligible artifacts, or counts them on a dry run.
func (a *runtimeControlAuthority) GCArtifacts(ctx context.Context, dryRun bool) (int, error) {
	if a.runtime == nil {
		return 0, errNoRuntime
	}
	// TTL and budget are left at their zero values so the runtime applies its
	// own policy defaults; supplying numbers here would make this screen the
	// author of a retention policy it does not own.
	result, err := a.runtime.GCArtifacts(ctx, dryRun, 0, 0)
	if err != nil {
		return 0, err
	}
	return len(result.CleanedFiles), nil
}

// --- Governed Codex control plane authority methods ---

func (a *runtimeControlAuthority) CodexHealth(ctx context.Context) (CodexHealthReport, error) {
	s, err := a.queryReads().client.Snapshot(ctx, control.AuthorityCodexHealth{Scope: a.queryScope()})
	return s.AuthorityCodexHealth, err
}

// codexHomeBoundaryStatus reports whether the Codex home a native Codex
// process would read is free of a user config.toml. It is a configuration
// observation only, never a claim that a provider turn has executed.
func codexHomeBoundaryStatus() (string, string) {
	s, _ := app.NewControlAdapter(nil).Snapshot(context.Background(), control.CodexBoundary{})
	return s.CodexBoundary.Status, s.CodexBoundary.Reason
}

// CodexDoctor is the explicit, bounded native doctor action. It returns only
// the sanitized projection defined by the adapter; raw config/auth/provider
// details never cross into TUI state or durable MARSHAL evidence.
func (a *runtimeControlAuthority) CodexDoctor(ctx context.Context) (codex.DoctorReport, error) {
	s, err := a.queryReads().client.Snapshot(ctx, control.AuthorityCodexDoctor{Scope: a.queryScope()})
	return s.AuthorityCodexDoctor, err
}

// ProviderModels asks the provider's installed CLI which models it offers,
// through the provider registry. Codex and Claude use the binary and runner
// of their governed clients; the others are found on PATH. An answer is
// reused for a while: the offer changes with an update or the account's
// plan, not between two commands.
func (a *runtimeControlAuthority) ProviderModels(ctx context.Context, name string) (providers.Catalog, error) {
	return a.queryReads().ProviderModels(ctx, control.ProviderModels{Name: name})
}

func (a *runtimeControlAuthority) CodexSelectModel(ctx context.Context, modelName string, expectedRevision int64) (model.ExecutionModelPreference, error) {
	if a == nil {
		return model.ExecutionModelPreference{}, errors.New("no authority")
	}
	if a.runtime == nil {
		return model.ExecutionModelPreference{}, errNoRuntime
	}
	return a.runtime.SetCodexModelPreference(ctx, modelName, expectedRevision)
}

func (a *runtimeControlAuthority) SelectedCodexModel(ctx context.Context) (string, error) {
	s, err := a.queryReads().client.Snapshot(ctx, control.AuthoritySelectedCodexModel{Scope: a.queryScope()})
	return s.AuthoritySelectedCodexModel, err
}

func (a *runtimeControlAuthority) CodexModelPreference(ctx context.Context) (model.ExecutionModelPreference, error) {
	if a == nil || a.runtime == nil {
		return model.ExecutionModelPreference{}, errNoRuntime
	}
	return a.queryReads().CodexModelPreference(ctx, control.CodexModelPreference{})
}

// DefaultCodexDispatchAgent returns the sole eligible, locally registered
// Codex worker when there is exactly one. It never guesses between several
// agents: ambiguity remains an operator choice in the dispatch form.
func (a *runtimeControlAuthority) DefaultCodexDispatchAgent(ctx context.Context) (string, error) {
	s, err := a.queryReads().client.Snapshot(ctx, control.AuthorityDefaultCodexDispatchAgent{Scope: a.queryScope()})
	return s.AuthorityDefaultCodexDispatchAgent, err
}

func (a *runtimeControlAuthority) DispatchCodexTask(ctx context.Context, req CodexTaskDispatchRequest) (app.RunResult, error) {
	if a == nil || a.runtime == nil {
		return app.RunResult{}, errNoRuntime
	}
	if err := codex.ValidateDangerousFlags([]string{req.TaskID, req.AgentID, req.Model}); err != nil {
		return app.RunResult{}, err
	}

	// A dispatch is Process 05 work, not a task/agent creation shortcut.  The
	// caller must name the exact plan-produced task and an already registered
	// worker before we probe a model, claim a lease, or create a session.
	taskID := strings.TrimSpace(req.TaskID)
	if taskID == "" {
		return app.RunResult{}, fmt.Errorf("%w: codex dispatch requires an existing task_id", model.ErrInvalid)
	}
	if _, err := a.Task(ctx, taskID); err != nil {
		return app.RunResult{}, fmt.Errorf("codex dispatch task %q: %w", taskID, err)
	}
	agentID := strings.TrimSpace(req.AgentID)
	if agentID == "" {
		var resolveErr error
		agentID, resolveErr = a.DefaultCodexDispatchAgent(ctx)
		if resolveErr != nil {
			return app.RunResult{}, resolveErr
		}
	}
	agents, err := a.queryReads().Agents(ctx, control.Agents{})
	if err != nil {
		return app.RunResult{}, fmt.Errorf("list agents for codex dispatch: %w", err)
	}
	foundAgent := false
	for _, agent := range agents {
		if agent.ID == agentID {
			foundAgent = true
			if agent.Status == model.AgentDisabled {
				return app.RunResult{}, fmt.Errorf("%w: codex dispatch agent %q is disabled", model.ErrInvalid, agentID)
			}
			if agent.ModelProvider != "codex" {
				return app.RunResult{}, fmt.Errorf("%w: codex dispatch agent %q is bound to provider %q, not codex", model.ErrInvalid, agentID, agent.ModelProvider)
			}
			break
		}
	}
	if !foundAgent {
		return app.RunResult{}, fmt.Errorf("%w: codex dispatch agent %q is not registered", model.ErrInvalid, agentID)
	}

	modelName := strings.TrimSpace(req.Model)
	if modelName == "" {
		var err error
		modelName, err = a.SelectedCodexModel(ctx)
		if err != nil {
			return app.RunResult{}, fmt.Errorf("resolve codex model: %w", err)
		}
	}
	if modelName == "" {
		return app.RunResult{}, fmt.Errorf("%w: no eligible codex model is selected", model.ErrInvalid)
	}

	runRes, err := a.runtime.Run(ctx, app.RunRequest{
		TaskID:           taskID,
		AgentID:          agentID,
		Adapter:          "codex",
		Model:            modelName,
		ExpectedRevision: req.ExpectedRevision,
	})
	if err != nil {
		return app.RunResult{}, err
	}
	a.mu.Lock()
	a.currentRun = runRes.RunID
	a.mu.Unlock()
	return runRes, nil
}

func (a *runtimeControlAuthority) CodexSessions(ctx context.Context) ([]CodexSessionSummary, error) {
	s, err := a.queryReads().client.Snapshot(ctx, control.AuthorityCodexSessions{Scope: a.queryScope()})
	return s.AuthorityCodexSessions, err
}

func (a *runtimeControlAuthority) CodexPlugins(ctx context.Context) ([]codex.PluginInfo, []codex.SkillInfo, error) {
	s, e := a.queryReads().client.Snapshot(ctx, control.CodexPlugins{})
	return s.CodexPlugins.Plugins, s.CodexPlugins.Skills, e
}

func (a *runtimeControlAuthority) LocalCodexSkills() ([]codex.SkillInfo, error) {
	if a == nil || a.runtime == nil {
		return nil, errNoRuntime
	}
	s, e := a.queryReads().client.Snapshot(context.Background(), control.LocalCodexSkills{})
	return s.LocalCodexSkills, e
}

func (a *runtimeControlAuthority) PreviewCodexSkill(name string) (string, error) {
	if a == nil || a.runtime == nil {
		return "", errNoRuntime
	}
	s, e := a.queryReads().client.Snapshot(context.Background(), control.PreviewCodexSkill{Name: name})
	return s.PreviewCodexSkill, e
}

func (a *runtimeControlAuthority) InstallCodexSkill(ctx context.Context, name, expectedDigest string) (string, error) {
	if a == nil || a.runtime == nil {
		return "", errNoRuntime
	}
	return a.runtime.InstallProjectCodexSkill(ctx, name, expectedDigest)
}

func (a *runtimeControlAuthority) RunCodexReview(ctx context.Context) (app.VerifyResult, error) {
	if a == nil || a.runtime == nil {
		return app.VerifyResult{}, errNoRuntime
	}
	return a.runtime.ReviewCurrentCommitWithCodex(ctx)
}

// --- Governed Claude control plane authority methods ---

func (a *runtimeControlAuthority) ClaudeHealth(ctx context.Context) (ClaudeHealthReport, error) {
	s, err := a.queryReads().client.Snapshot(ctx, control.AuthorityClaudeHealth{Scope: a.queryScope()})
	return s.AuthorityClaudeHealth, err
}

// ClaudeDoctor is the explicit, bounded native doctor action. It returns only
// a typed verdict, never the raw report, which carries host paths.
func (a *runtimeControlAuthority) ClaudeDoctor(ctx context.Context) (claude.DoctorReport, error) {
	s, err := a.queryReads().client.Snapshot(ctx, control.AuthorityClaudeDoctor{Scope: a.queryScope()})
	return s.AuthorityClaudeDoctor, err
}

func (a *runtimeControlAuthority) ClaudeSelectModel(ctx context.Context, modelName string, expectedRevision int64) (model.ExecutionModelPreference, error) {
	if a == nil || a.runtime == nil {
		return model.ExecutionModelPreference{}, errNoRuntime
	}
	return a.runtime.SetClaudeModelPreference(ctx, modelName, expectedRevision)
}

func (a *runtimeControlAuthority) ClaudeModelPreference(ctx context.Context) (model.ExecutionModelPreference, error) {
	if a == nil || a.runtime == nil {
		return model.ExecutionModelPreference{}, errNoRuntime
	}
	return a.queryReads().ClaudeModelPreference(ctx, control.ClaudeModelPreference{})
}

func (a *runtimeControlAuthority) SelectedClaudeModel(ctx context.Context) (string, error) {
	s, err := a.queryReads().client.Snapshot(ctx, control.AuthoritySelectedClaudeModel{Scope: a.queryScope()})
	return s.AuthoritySelectedClaudeModel, err
}

// DefaultClaudeDispatchAgent returns the sole eligible, locally registered
// Claude worker when there is exactly one. It never guesses between several.
func (a *runtimeControlAuthority) DefaultClaudeDispatchAgent(ctx context.Context) (string, error) {
	s, err := a.queryReads().client.Snapshot(ctx, control.AuthorityDefaultClaudeDispatchAgent{Scope: a.queryScope()})
	return s.AuthorityDefaultClaudeDispatchAgent, err
}

func (a *runtimeControlAuthority) DispatchClaudeTask(ctx context.Context, req ClaudeTaskDispatchRequest) (app.RunResult, error) {
	if a == nil || a.runtime == nil {
		return app.RunResult{}, errNoRuntime
	}
	if strings.TrimSpace(req.TaskID) == "" {
		return app.RunResult{}, fmt.Errorf("%w: task_id is required", model.ErrInvalid)
	}
	if _, err := a.Task(ctx, req.TaskID); err != nil {
		return app.RunResult{}, err
	}
	agentID := strings.TrimSpace(req.AgentID)
	if agentID == "" {
		resolved, resolveErr := a.DefaultClaudeDispatchAgent(ctx)
		if resolveErr != nil {
			return app.RunResult{}, resolveErr
		}
		agentID = resolved
	}
	modelName := strings.TrimSpace(req.Model)
	if modelName == "" {
		// A selection failure must not silently downgrade to whatever the
		// binary happens to resolve; leave it empty and let the adapter apply
		// the governed default.
		if selected, err := a.SelectedClaudeModel(ctx); err == nil {
			modelName = selected
		}
	}
	return a.runtime.Run(ctx, app.RunRequest{
		TaskID:           req.TaskID,
		AgentID:          agentID,
		Adapter:          "claude",
		Model:            modelName,
		ExpectedRevision: req.ExpectedRevision,
	})
}

func (a *runtimeControlAuthority) ClaudeSessions(ctx context.Context) ([]ClaudeSessionSummary, error) {
	s, err := a.queryReads().client.Snapshot(ctx, control.AuthorityClaudeSessions{Scope: a.queryScope()})
	return s.AuthorityClaudeSessions, err
}

// GoalMutation forwards explicit composer operations through the workspace's
// local control context. Canonical app services own all mutation semantics.
func (a *runtimeControlAuthority) GoalMutation(ctx context.Context, e app.CommandEnvelope, verb, text string) (model.GoalContract, error) {
	if a.runtime == nil {
		return model.GoalContract{}, errNoRuntime
	}
	if a.localControlErr != nil {
		return model.GoalContract{}, a.localControlErr
	}
	ctx = a.localControl.Context(ctx)
	switch verb {
	case "create":
		return a.runtime.CommandCreateGoal(ctx, e, text)
	case "edit":
		return a.runtime.CommandEditGoal(ctx, e, app.GoalEdit{DesiredOutcome: text, Reason: "owner edited outcome"})
	case "add-constraint":
		return a.runtime.CommandAddGoalConstraint(ctx, e, text)
	case "rm-constraint":
		return a.runtime.CommandRemoveGoalConstraint(ctx, e, text)
	default:
		return model.GoalContract{}, model.ErrInvalid
	}
}

func (a *runtimeControlAuthority) GoalRevision(ctx context.Context, goalID string, revision int64) (model.GoalContract, error) {
	if a.store == nil {
		return model.GoalContract{}, errors.New("no store is attached")
	}
	return a.queryReads().GoalRevision(ctx, control.GoalRevision{ID: goalID, Revision: revision})
}
func (a *runtimeControlAuthority) GoalProgress(ctx context.Context) (app.GoalProgress, error) {
	s, err := a.queryReads().client.Snapshot(ctx, control.AuthorityGoalProgress{Scope: a.queryScope()})
	return s.AuthorityGoalProgress, err
}

package app

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/Zen1th53/marshal/internal/adapter"
	"github.com/Zen1th53/marshal/internal/adapter/claude"
	"github.com/Zen1th53/marshal/internal/adapter/codex"
	"github.com/Zen1th53/marshal/internal/adapter/providers"
	"github.com/Zen1th53/marshal/internal/app/control"
	"github.com/Zen1th53/marshal/internal/auth"
	"github.com/Zen1th53/marshal/internal/authz"
	"github.com/Zen1th53/marshal/internal/evidence"
	"github.com/Zen1th53/marshal/internal/execution"
	"github.com/Zen1th53/marshal/internal/model"
	"github.com/Zen1th53/marshal/internal/optimization"
	"github.com/Zen1th53/marshal/internal/plan"
	"github.com/Zen1th53/marshal/internal/project"
	"github.com/Zen1th53/marshal/internal/projectid"
	"github.com/Zen1th53/marshal/internal/resources"
	"github.com/Zen1th53/marshal/internal/store"
	"github.com/Zen1th53/marshal/internal/verification"
	"github.com/Zen1th53/marshal/internal/viewdata"
	"github.com/Zen1th53/marshal/internal/worker"
)

type queryAuthority struct {
	runtime    *Runtime
	store      *store.Store
	sessionID  string
	projectID  projectid.ID
	currentRun string
}
type PlanState = viewdata.PlanState
type CodexHealthReport = viewdata.CodexHealthReport
type ClaudeHealthReport = viewdata.ClaudeHealthReport
type CodexSessionSummary = viewdata.CodexSessionSummary
type ClaudeSessionSummary = viewdata.ClaudeSessionSummary
type RuntimeStatus = viewdata.RuntimeStatus

func (a *queryAuthority) GetRun(ctx context.Context, runID string) (execution.ExecutionRun, error) {
	service, err := a.execution()
	if err != nil {
		return execution.ExecutionRun{}, err
	}
	return service.GetRun(ctx, runID)
}
func (a *queryAuthority) CurrentRunID(ctx context.Context) (string, error) {
	currentRun := a.currentRun
	if currentRun != "" {
		return currentRun, nil
	}
	service, err := a.execution()
	if err != nil {
		return "", err
	}
	engine := service.Engine()
	if engine == nil {
		return "", errors.New("the execution engine is unavailable")
	}
	runs, err := engine.ListRuns(ctx)
	if err != nil {
		return "", err
	}
	// The newest run belonging to this session. Choosing by session rather
	// than by recency alone keeps one workspace from acting on another's run.
	for i := len(runs) - 1; i >= 0; i-- {
		if runs[i].SessionID == a.sessionID {
			return runs[i].RunID, nil
		}
	}
	return "", nil
}
func (a *queryAuthority) Task(ctx context.Context, taskID string) (model.Task, error) {
	if a.runtime == nil {
		return model.Task{}, errControlNoRuntime
	}
	return a.runtime.Task(ctx, taskID)
}
func (a *queryAuthority) PendingApprovals(ctx context.Context) ([]*execution.RuntimeApproval, error) {
	return a.approvalRecords(ctx, true)
}
func (a *queryAuthority) ResolvedApprovals(ctx context.Context) ([]*execution.RuntimeApproval, error) {
	return a.approvalRecords(ctx, false)
}
func (a *queryAuthority) Approval(ctx context.Context, approvalID string) (*execution.RuntimeApproval, error) {
	if strings.HasPrefix(approvalID, "goal-confirm:") {
		goal, err := a.CurrentGoal(ctx)
		if err != nil {
			return nil, err
		}
		record := goalApprovalRecord(goal)
		if record.ApprovalID != approvalID {
			return nil, fmt.Errorf("goal approval %s is stale", approvalID)
		}
		return record, nil
	}
	if strings.HasPrefix(approvalID, "plan-approve:") {
		service, err := a.plans()
		if err != nil {
			return nil, err
		}
		current, err := service.Current(ctx, a.projectID)
		if err != nil {
			return nil, err
		}
		record := planApprovalRecord(current)
		if record.ApprovalID != approvalID {
			return nil, fmt.Errorf("plan approval %s is stale", approvalID)
		}
		return record, nil
	}
	manager, err := a.approvals()
	if err != nil {
		return nil, err
	}
	return manager.GetApproval(approvalID)
}
func (a *queryAuthority) CurrentPlan(ctx context.Context) (PlanState, error) {
	service, err := a.plans()
	if err != nil {
		return PlanState{}, err
	}
	current, err := service.Current(ctx, a.projectID)
	if err != nil {
		return PlanState{}, err
	}
	return planState(current), nil
}
func (a *queryAuthority) Checkpoint(ctx context.Context, checkpointID string) (execution.CheckpointRecord, error) {
	service, err := a.execution()
	if err != nil {
		return execution.CheckpointRecord{}, err
	}
	return service.Checkpoint(ctx, checkpointID)
}
func (a *queryAuthority) Checkpoints(ctx context.Context) ([]execution.CheckpointRecord, error) {
	service, err := a.execution()
	if err != nil {
		return nil, err
	}
	engine := service.Engine()
	if engine == nil {
		return nil, errors.New("the execution engine is unavailable")
	}
	runs, err := engine.ListRuns(ctx)
	if err != nil {
		return nil, err
	}
	var records []execution.CheckpointRecord
	for _, run := range runs {
		if run.SessionID != a.sessionID {
			continue
		}
		records = append(records, run.Checkpoints...)
	}
	// Newest first, so the list reads the way a user expects and the default
	// selection is the most recent state rather than the oldest.
	for i, j := 0, len(records)-1; i < j; i, j = i+1, j-1 {
		records[i], records[j] = records[j], records[i]
	}
	return records, nil
}
func (a *queryAuthority) ActiveCanaries(ctx context.Context) ([]optimization.Canary, error) {
	if a.runtime == nil || a.runtime.Optimization() == nil {
		return nil, errControlNoRuntime
	}
	return a.runtime.Optimization().ActiveCanaries(ctx)
}
func (a *queryAuthority) Canary(ctx context.Context, canaryID string) (optimization.Canary, error) {
	if a.runtime == nil || a.runtime.Optimization() == nil {
		return optimization.Canary{}, errControlNoRuntime
	}
	return a.runtime.Optimization().CanaryStatus(ctx, canaryID)
}
func (a *queryAuthority) ExecutionPlan(ctx context.Context) (plan.ExecutionPlan, error) {
	service, err := a.plans()
	if err != nil {
		return plan.ExecutionPlan{}, err
	}
	return service.Current(ctx, a.projectID)
}
func (a *queryAuthority) Verification(ctx context.Context, sessionID string) (verification.Session, error) {
	service, err := a.verification()
	if err != nil {
		return verification.Session{}, err
	}
	return service.Current(ctx, sessionID)
}
func (a *queryAuthority) CurrentVerification(ctx context.Context) (verification.Session, error) {
	runID, err := a.CurrentRunID(ctx)
	if err != nil {
		return verification.Session{}, err
	}
	if runID == "" {
		return verification.Session{}, errors.New("no run is active in this session")
	}
	service, err := a.verification()
	if err != nil {
		return verification.Session{}, err
	}
	return service.CurrentForRun(ctx, runID)
}
func (a *queryAuthority) Attestation(ctx context.Context, sessionID string) (verification.CompletionAttestation, error) {
	service, err := a.verification()
	if err != nil {
		return verification.CompletionAttestation{}, err
	}
	return service.Attestation(ctx, sessionID)
}
func (a *queryAuthority) PlanTasks(ctx context.Context) ([]model.Task, error) {
	service, err := a.plans()
	if err != nil {
		return nil, err
	}
	current, err := service.Current(ctx, a.projectID)
	if err != nil {
		return nil, err
	}
	// The plan's own task definitions are what an import carries. They are
	// converted to canonical task rows without adding anything: the plan is
	// the author of this work, and inventing a field here would be the TUI
	// deciding something Process 04 owns.
	tasks := make([]model.Task, 0, len(current.Tasks))
	for _, task := range current.Tasks {
		tasks = append(tasks, model.Task{
			ID:    task.ID,
			Title: task.Title,
			// A newly imported task is proposed until the scheduler readies it.
			Status: model.TaskProposed,
			// The plan's dependency edges travel with the task, because a task
			// imported without them would be schedulable out of order.
			Dependencies: task.DependsOn,
		})
	}
	return tasks, nil
}
func (a *queryAuthority) MemoryRecord(ctx context.Context, memoryID string) (model.MemoryRecordV2, error) {
	service, err := a.memory()
	if err != nil {
		return model.MemoryRecordV2{}, err
	}
	return service.Get(ctx, a.memoryPrincipal(), a.runtime.ProjectID(), memoryID)
}
func (a *queryAuthority) RecallRecent(ctx context.Context, limit int) ([]model.MemoryRecordV2, error) {
	service, err := a.memory()
	if err != nil {
		return nil, err
	}
	return service.ListRecent(ctx, a.memoryPrincipal(), a.runtime.ProjectID(), limit)
}
func (a *queryAuthority) RuntimeStatus(ctx context.Context) (RuntimeStatus, error) {
	if a == nil || a.runtime == nil {
		return RuntimeStatus{}, errControlNoRuntime
	}
	status, err := a.runtime.Status(ctx)
	if err != nil {
		return RuntimeStatus{}, err
	}
	return RuntimeStatus{ProjectID: status.Project.ID, ProjectName: status.Project.Repository,
		SchemaVersion: status.SchemaVersion, AgentCount: status.AgentCount,
		SessionCount: status.SessionCount, TaskCount: status.TaskCount,
		LeaseCount: status.LeaseCount, Honeypot: status.Honeypot}, nil
}
func (a *queryAuthority) CollectResources(ctx context.Context) (resources.Snapshot, error) {
	// Collector.Collect is deliberately read-only.  It does not require a
	// runtime path, and an empty state path avoids disclosing project paths.
	return resources.NewCollector().Collect(ctx, ""), nil
}
func (a *queryAuthority) TokenMetadata(ctx context.Context) ([]auth.TokenRecord, error) {
	if a.runtime == nil {
		return nil, errControlNoRuntime
	}
	return a.runtime.TokenMetadata(ctx)
}
func (a *queryAuthority) CodexHealth(ctx context.Context) (CodexHealthReport, error) {
	if a == nil || a.runtime == nil {
		return CodexHealthReport{Verdict: "no runtime attached"}, errControlNoRuntime
	}
	checks := make(map[string]string)
	checks["runtime"] = "attached"
	appServerStatus, appServerReason := codexHomeBoundaryStatus()
	checks["codex-home"] = appServerStatus

	if candidate := a.runtime.Adapter("codex"); candidate != nil {
		if probe, err := candidate.Probe(ctx); err == nil {
			var bin string
			if client, ok := candidate.(*codex.Client); ok {
				bin = client.Binary()
			}
			checks["probe"] = "passed"
			checks["capabilities"] = "governed"
			return CodexHealthReport{
				Available:       probe.Available,
				BinaryPath:      bin,
				Version:         probe.Version,
				AppServerStatus: appServerStatus,
				AppServerReason: appServerReason,
				Checks:          checks,
				Verdict:         "Codex CLI ready and governed",
				CheckedAt:       time.Now().UTC(),
			}, nil
		}
	}
	binary, err := project.FindBinary("codex")
	if err != nil {
		checks["binary"] = "not found"
		return CodexHealthReport{
			Available:       false,
			BinaryPath:      "",
			AppServerStatus: appServerStatus,
			AppServerReason: appServerReason,
			Checks:          checks,
			Verdict:         "Codex CLI executable not found in PATH",
			CheckedAt:       time.Now().UTC(),
		}, nil
	}
	checks["binary"] = binary
	runner := worker.New(10*time.Second, 2*time.Second, 8<<20)
	client := codex.New(binary, runner)
	probe, err := client.Probe(ctx)
	if err != nil {
		checks["probe"] = "failed: " + err.Error()
		return CodexHealthReport{
			Available:       false,
			BinaryPath:      binary,
			AppServerStatus: appServerStatus,
			AppServerReason: appServerReason,
			Checks:          checks,
			Verdict:         fmt.Sprintf("probe failed: %v", err),
			CheckedAt:       time.Now().UTC(),
		}, nil
	}
	checks["probe"] = "passed"
	return CodexHealthReport{
		Available:       probe.Available,
		BinaryPath:      binary,
		Version:         probe.Version,
		AppServerStatus: appServerStatus,
		AppServerReason: appServerReason,
		Checks:          checks,
		Verdict:         "Codex CLI ready and governed",
		CheckedAt:       time.Now().UTC(),
	}, nil
}
func (a *queryAuthority) CodexDoctor(ctx context.Context) (codex.DoctorReport, error) {
	client, err := a.getCodexClient(ctx)
	if err != nil {
		return codex.DoctorReport{}, err
	}
	return codex.Doctor(ctx, client.Binary(), client.Runner())
}
func (a *queryAuthority) ClaudeHealth(ctx context.Context) (ClaudeHealthReport, error) {
	if a == nil || a.runtime == nil {
		return ClaudeHealthReport{Verdict: "no runtime attached"}, errControlNoRuntime
	}
	checks := make(map[string]string)
	streamStatus, streamReason := claudeStreamBoundaryStatus()
	checks["stream_boundary"] = streamStatus

	binary, err := project.FindBinary("claude")
	if err != nil {
		checks["binary"] = "not found"
		return ClaudeHealthReport{
			Available:    false,
			StreamStatus: streamStatus,
			StreamReason: streamReason,
			Checks:       checks,
			Verdict:      "Claude CLI executable not found in PATH",
			CheckedAt:    time.Now().UTC(),
		}, nil
	}
	checks["binary"] = binary
	runner := worker.New(30*time.Second, 3*time.Second, 8<<20)
	client := claude.New(binary, runner)
	probe, err := client.Probe(ctx)
	if err != nil {
		checks["probe"] = "failed: " + err.Error()
		return ClaudeHealthReport{
			Available:    false,
			BinaryPath:   binary,
			StreamStatus: streamStatus,
			StreamReason: streamReason,
			Checks:       checks,
			Verdict:      fmt.Sprintf("probe failed: %v", err),
			CheckedAt:    time.Now().UTC(),
		}, nil
	}
	checks["probe"] = "passed"
	return ClaudeHealthReport{
		Available:    probe.Available,
		BinaryPath:   binary,
		Version:      probe.Version,
		StreamStatus: streamStatus,
		StreamReason: streamReason,
		Checks:       checks,
		Verdict:      "Claude CLI ready and governed",
		CheckedAt:    time.Now().UTC(),
	}, nil
}
func (a *queryAuthority) ClaudeDoctor(ctx context.Context) (claude.DoctorReport, error) {
	client, err := a.getClaudeClient(ctx)
	if err != nil {
		return claude.DoctorReport{}, err
	}
	return claude.Doctor(ctx, client.Binary(), client.Runner())
}
func (a *queryAuthority) CodexSessions(ctx context.Context) ([]CodexSessionSummary, error) {
	if a == nil || a.runtime == nil {
		return nil, errControlNoRuntime
	}
	st := a.runtime.Store()
	if st == nil {
		return nil, errors.New("no store attached")
	}
	runs, err := st.WorkerRunsByAdapter(ctx, "codex", 20)
	if err != nil {
		return nil, err
	}
	summaries := make([]CodexSessionSummary, 0, len(runs))
	for _, r := range runs {
		var fin time.Time
		if r.EndedAt != nil {
			fin = *r.EndedAt
		}
		modelName := "UNKNOWN"
		// A worker-run's AdapterVersion is the CLI version, not its model.
		// The model is immutable execution evidence captured at completion.
		if node, evidenceErr := a.runtime.Evidence(ctx, evidence.NodeID("EVIDENCE-RUN-"+r.ID+"-COMMAND")); evidenceErr == nil {
			if effective := strings.TrimSpace(node.Metadata["effective_model"]); effective != "" {
				modelName = effective
			} else if requested := strings.TrimSpace(node.Metadata["requested_model"]); requested != "" {
				modelName = requested
			}
		}
		summaries = append(summaries, CodexSessionSummary{
			SessionID: r.SessionID,
			TaskID:    r.TaskID,
			RunID:     r.ID,
			Model:     modelName,
			Status:    string(r.Status),
			StartedAt: r.StartedAt,
			EndedAt:   fin,
		})
	}
	return summaries, nil
}
func (a *queryAuthority) ClaudeSessions(ctx context.Context) ([]ClaudeSessionSummary, error) {
	if a == nil || a.runtime == nil {
		return nil, errControlNoRuntime
	}
	st := a.runtime.Store()
	if st == nil {
		return nil, errors.New("no store attached")
	}
	runs, err := st.WorkerRunsByAdapter(ctx, "claude", 20)
	if err != nil {
		return nil, err
	}
	summaries := make([]ClaudeSessionSummary, 0, len(runs))
	for _, r := range runs {
		var fin time.Time
		if r.EndedAt != nil {
			fin = *r.EndedAt
		}
		// WorkerRun carries no model column; the selected model is recorded on
		// the run's evidence node. Report UNKNOWN rather than inventing one.
		summaries = append(summaries, ClaudeSessionSummary{
			SessionID: r.SessionID,
			TaskID:    r.TaskID,
			RunID:     r.ID,
			Model:     "UNKNOWN",
			Status:    string(r.Status),
			StartedAt: r.StartedAt,
			EndedAt:   fin,
		})
	}
	return summaries, nil
}
func (a *queryAuthority) GoalProgress(ctx context.Context) (GoalProgress, error) {
	if a.runtime == nil {
		return GoalProgress{}, errControlNoRuntime
	}
	return a.runtime.GoalProgress(ctx, a.sessionID)
}
func (a *queryAuthority) DefaultCodexDispatchAgent(ctx context.Context) (string, error) {
	if a == nil || a.runtime == nil {
		return "", errControlNoRuntime
	}
	agents, err := a.runtime.Agents(ctx)
	if err != nil {
		return "", err
	}
	var eligible []model.Agent
	for _, agent := range agents {
		if agent.Status != model.AgentDisabled && agent.ModelProvider == "codex" {
			eligible = append(eligible, agent)
		}
	}
	if len(eligible) != 1 {
		return "", fmt.Errorf("%w: agent_id is required because %d eligible local Codex agents are registered", model.ErrInvalid, len(eligible))
	}
	return eligible[0].ID, nil
}
func (a *queryAuthority) DefaultClaudeDispatchAgent(ctx context.Context) (string, error) {
	if a == nil || a.runtime == nil {
		return "", errControlNoRuntime
	}
	agents, err := a.runtime.Agents(ctx)
	if err != nil {
		return "", err
	}
	var eligible []string
	for _, agent := range agents {
		if agent.Status != model.AgentDisabled && agent.ModelProvider == "claude" {
			eligible = append(eligible, agent.ID)
		}
	}
	if len(eligible) == 1 {
		return eligible[0], nil
	}
	if len(eligible) == 0 {
		return "", fmt.Errorf("%w: no enabled local Claude agent is registered", model.ErrUnavailable)
	}
	return "", fmt.Errorf("%w: agent_id is required because %d eligible local Claude agents are registered", model.ErrInvalid, len(eligible))
}
func (a *queryAuthority) SelectedCodexModel(ctx context.Context) (string, error) {
	if a == nil || a.runtime == nil {
		return "", errors.New("no authority")
	}
	if preference, err := a.runtime.CodexModelPreference(ctx); err == nil {
		return preference.Model, nil
	} else if !errors.Is(err, model.ErrNotFound) {
		return "", err
	}
	catalog, err := a.ProviderModels(ctx, "codex")
	if err != nil {
		return "", err
	}
	return catalog.Default, nil
}
func (a *queryAuthority) SelectedClaudeModel(ctx context.Context) (string, error) {
	if a == nil || a.runtime == nil {
		return "", errControlNoRuntime
	}
	if preference, err := a.runtime.ClaudeModelPreference(ctx); err == nil {
		if preference.Model != "" {
			return preference.Model, nil
		}
	}
	// No stored selection. Unlike Codex, whose catalog is a cheap subcommand,
	// Claude discovery starts a real session to read its resolved model, so
	// probing here would bill a session and stall the caller before the one
	// the operator actually asked for. An empty answer is correct: it means
	// "no explicit selection", and the CLI then applies its own default.
	return "", nil
}
func (a *queryAuthority) execution() (*ExecutionService, error) {
	if a == nil || a.runtime == nil {
		return nil, errControlNoRuntime
	}
	service := a.runtime.Execution()
	if service == nil {
		return nil, errors.New("the execution service is unavailable in this runtime")
	}
	return service, nil
}
func (a *queryAuthority) approvals() (*execution.ApprovalManager, error) {
	service, err := a.execution()
	if err != nil {
		return nil, err
	}
	engine := service.Engine()
	if engine == nil {
		return nil, errors.New("the execution engine is unavailable")
	}
	manager := engine.ApprovalManager()
	if manager == nil {
		return nil, errors.New("the approval manager is unavailable")
	}
	return manager, nil
}
func (a *queryAuthority) approvalRecords(ctx context.Context, pendingOnly bool) ([]*execution.RuntimeApproval, error) {
	service, err := a.execution()
	if err != nil {
		return nil, err
	}
	engine := service.Engine()
	if engine == nil {
		return nil, errors.New("the execution engine is unavailable")
	}
	runs, err := engine.ListRuns(ctx)
	if err != nil {
		return nil, err
	}
	manager := engine.ApprovalManager()

	var records []*execution.RuntimeApproval
	seen := make(map[string]struct{})
	// The approval manager is durable for the whole local runtime, while a
	// Control workspace is deliberately scoped to one session. Keep the
	// authoritative provider-native records visible, but never surface an
	// unrelated session's pending approval here.
	allowedRunIDs := make(map[string]struct{})
	if goal, goalErr := a.CurrentGoal(ctx); goalErr == nil && goal.Confirmation != model.ConfirmationNeedsInput {
		record := goalApprovalRecord(goal)
		if (record.Status == execution.ApprovalRequested) == pendingOnly {
			records = append(records, record)
			seen[record.ApprovalID] = struct{}{}
		}
	}
	if plans, planErr := a.plans(); planErr == nil {
		if current, currentErr := plans.Current(ctx, a.projectID); currentErr == nil &&
			(current.State == plan.StateReady || current.State == plan.StateApproved || current.State == plan.StateCancelled) {
			record := planApprovalRecord(current)
			if (record.Status == execution.ApprovalRequested) == pendingOnly {
				records = append(records, record)
				seen[record.ApprovalID] = struct{}{}
			}
		}
	}
	for _, run := range runs {
		if run.SessionID != a.sessionID {
			continue
		}
		allowedRunIDs[run.RunID] = struct{}{}
		ids := make([]string, 0, len(run.Approvals))
		for id := range run.Approvals {
			ids = append(ids, id)
		}
		sort.Strings(ids)
		for _, id := range ids {
			// Prefer the manager's copy, which is the authority on the current
			// status; fall back to the run's record when it has none.
			if manager != nil {
				if live, err := manager.GetApproval(id); err == nil && live != nil {
					if (live.Status == execution.ApprovalRequested) == pendingOnly {
						records = append(records, live)
						seen[live.ApprovalID] = struct{}{}
					}
					continue
				}
			}
			record := run.Approvals[id]
			if (record.Status == execution.ApprovalRequested) == pendingOnly {
				copied := record
				records = append(records, &copied)
				seen[copied.ApprovalID] = struct{}{}
			}
		}
	}
	// Provider-native approvals may arrive while a task is already RUNNING and
	// therefore are not represented in run.Approvals. The manager is the
	// canonical durable queue for those records as well.
	if manager != nil {
		all, listErr := manager.ListApprovals()
		if listErr != nil {
			return nil, listErr
		}
		for i := range all {
			record := all[i]
			if _, belongsToSession := allowedRunIDs[record.RunID]; !belongsToSession {
				continue
			}
			if _, exists := seen[record.ApprovalID]; exists || (record.Status == execution.ApprovalRequested) != pendingOnly {
				continue
			}
			copied := record
			records = append(records, &copied)
			seen[copied.ApprovalID] = struct{}{}
		}
	}
	sort.SliceStable(records, func(i, j int) bool {
		if records[i].CreatedAt.Equal(records[j].CreatedAt) {
			return records[i].ApprovalID < records[j].ApprovalID
		}
		return records[i].CreatedAt.Before(records[j].CreatedAt)
	})
	return records, nil
}
func (a *queryAuthority) plans() (*PlanService, error) {
	if a == nil || a.runtime == nil {
		return nil, errControlNoRuntime
	}
	service := a.runtime.Plans()
	if service == nil {
		return nil, errors.New("the plan service is unavailable in this runtime")
	}
	return service, nil
}
func (a *queryAuthority) verification() (*VerificationService, error) {
	if a == nil || a.runtime == nil {
		return nil, errControlNoRuntime
	}
	service := a.runtime.Verification()
	if service == nil {
		return nil, errors.New("the verification service is unavailable in this runtime")
	}
	return service, nil
}
func (a *queryAuthority) memory() (*MemoryService, error) {
	if a == nil || a.runtime == nil {
		return nil, errControlNoRuntime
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
func (a *queryAuthority) memoryPrincipal() authz.Principal {
	return authz.Principal{
		ID: a.sessionID,
		// The session is an operator principal, not a synthetic role name.
		// Authorities remain explicit; the TUI does not grant itself any.
		Role: authz.Role{Name: "orchestrator", Authorities: []authz.Authority{authz.AuthorityTaskPlan}},
	}
}

func (a *queryAuthority) CurrentGoal(ctx context.Context) (model.GoalContract, error) {
	if a.store == nil {
		return model.GoalContract{}, errors.New("no store is attached")
	}
	return a.store.GetActiveGoalContract(ctx, a.sessionID)
}
func (a *queryAuthority) CodexModelPreference(ctx context.Context) (model.ExecutionModelPreference, error) {
	if a == nil || a.runtime == nil {
		return model.ExecutionModelPreference{}, errControlNoRuntime
	}
	return a.runtime.CodexModelPreference(ctx)
}
func (a *queryAuthority) ClaudeModelPreference(ctx context.Context) (model.ExecutionModelPreference, error) {
	if a == nil || a.runtime == nil {
		return model.ExecutionModelPreference{}, errControlNoRuntime
	}
	return a.runtime.ClaudeModelPreference(ctx)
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
func planApprovalRecord(current plan.ExecutionPlan) *execution.RuntimeApproval {
	state := string(current.State)
	status := execution.ApprovalRequested
	if current.State == plan.StateApproved {
		status = execution.ApprovalApproved
	} else if current.State == plan.StateCancelled {
		status = execution.ApprovalDenied
	}
	digest := fmt.Sprintf("%s/%s", current.Goal.RequestDigest, current.Goal.ConstraintDigest)
	return &execution.RuntimeApproval{
		ApprovalID: "plan-approve:" + current.ID,
		PlanID:     current.ID, PlanVersion: current.Version, OperationType: "PLAN_APPROVE",
		TargetResource: current.ID, Scope: string(current.ProjectID),
		ActionDigest: digest, StateDigest: execution.ComputeStateDigest(state), Status: status,
		CreatedAt: current.UpdatedAt,
	}
}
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
func codexHomeBoundaryStatus() (string, string) {
	if err := codex.RequireAppServerConfigFree(); err != nil {
		if errors.Is(err, model.ErrPolicyDenied) {
			return "BLOCKED", "USER_CONFIG_PRESENT"
		}
		return "UNKNOWN", "CONFIG_BOUNDARY_UNAVAILABLE"
	}
	return "CONFIG_FREE", "CONFIG_FREE_VERIFIED"
}
func claudeStreamBoundaryStatus() (string, string) {
	governed, err := claude.EnsureGovernedClaudeHome()
	if err != nil {
		return "UNKNOWN", "cannot verify governed CLAUDE_CONFIG_DIR"
	}
	if _, statErr := os.Stat(filepath.Join(governed, "settings.json")); statErr == nil {
		return "BLOCKED", "governed CLAUDE_CONFIG_DIR still carries host settings"
	}
	return "CONFIG_FREE", "governed CLAUDE_CONFIG_DIR is settings-free"
}
func (a *queryAuthority) getCodexClient(ctx context.Context) (*codex.Client, error) {
	return (&ControlAdapter{runtime: a.runtime}).getCodexClient(ctx)
}
func (a *queryAuthority) getClaudeClient(ctx context.Context) (*claude.Client, error) {
	return (&ControlAdapter{runtime: a.runtime}).getClaudeClient(ctx)
}
func (a *ControlAdapter) authorityReads(s control.AuthorityScope) *queryAuthority {
	st := a.queryStore
	return &queryAuthority{runtime: a.runtime, store: st, sessionID: s.SessionID, projectID: s.ProjectID, currentRun: s.CurrentRun}
}

func (a *queryAuthority) ProviderModels(ctx context.Context, name string) (providers.Catalog, error) {
	return (&ControlAdapter{runtime: a.runtime}).providerModels(ctx, name)
}
func (a *queryAuthority) CodexPlugins(ctx context.Context) ([]codex.PluginInfo, []codex.SkillInfo, error) {
	if a == nil || a.runtime == nil {
		return nil, nil, errControlNoRuntime
	}
	var plugins []codex.PluginInfo
	var skills []codex.SkillInfo
	var discoveryErr error

	var binary string
	var runner adapter.ProcessRunner
	if candidate := a.runtime.Adapter("codex"); candidate != nil {
		if client, ok := candidate.(*codex.Client); ok {
			binary = client.Binary()
			runner = client.Runner()
		}
	}
	if binary == "" {
		if bin, err := project.FindBinary("codex"); err == nil {
			binary = bin
			runner = worker.New(10*time.Second, 2*time.Second, 8<<20)
		}
	}
	if binary != "" && runner != nil {
		if p, err := codex.DiscoverPlugins(ctx, binary, runner); err == nil {
			plugins = p
		} else {
			discoveryErr = fmt.Errorf("plugin discovery failed: %w; use /codex cli plugin list to inspect native support", err)
		}
	} else {
		discoveryErr = errors.New("plugin discovery unavailable: install Codex and make codex available on PATH, then retry")
	}

	s, err := a.LocalCodexSkills()
	skills = s
	if err != nil {
		discoveryErr = errors.Join(discoveryErr, fmt.Errorf("local skill discovery failed: %w; check local SKILL.md files", err))
	}

	return plugins, skills, discoveryErr
}
func (a *queryAuthority) LocalCodexSkills() ([]codex.SkillInfo, error) {
	if a.runtime == nil {
		return nil, errControlNoRuntime
	}
	return a.runtime.ProjectCodexSkills()
}
func (a *queryAuthority) VerifyStateBackup(ctx context.Context, backupPath string) (BackupProof, error) {
	if a == nil || a.runtime == nil {
		return BackupProof{}, errControlNoRuntime
	}
	if a.projectID == "" {
		return BackupProof{}, errors.New("restore requires a canonical project identity")
	}
	schema, err := a.runtime.Store().SchemaVersion(ctx)
	if err != nil {
		return BackupProof{}, err
	}
	// A backup carries the store's project row, which is what verification
	// compares, not the canonical binding identity.
	row, err := a.runtime.Store().Project(ctx)
	if err != nil {
		return BackupProof{}, err
	}
	metadata, err := VerifyStateBackup(ctx, backupPath, row.ID, schema)
	if err != nil {
		return BackupProof{}, err
	}
	return BackupProof{Digest: metadata.DatabaseSHA256, SchemaVersion: metadata.SchemaVersion, CreatedAt: metadata.CreatedAt}, nil
}

type BackupProof = viewdata.BackupProof

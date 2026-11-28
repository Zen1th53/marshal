package app

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/Zen1th53/marshal/internal/adapter/providers"
	"github.com/Zen1th53/marshal/internal/app/control"
	"github.com/Zen1th53/marshal/internal/execution"
	"github.com/Zen1th53/marshal/internal/model"
	"github.com/Zen1th53/marshal/internal/store"
	"github.com/Zen1th53/marshal/internal/worker"
)

func (a *ControlAdapter) querySnapshot(ctx context.Context, q control.Query, out control.Snapshot) (control.Snapshot, error) {
	st := a.queryStore
	if st == nil && a.runtime != nil {
		st = a.runtime.Store()
	}
	var err error
	switch q := q.(type) {
	case control.CodexBoundary:
		out.CodexBoundary.Status, out.CodexBoundary.Reason = codexHomeBoundaryStatus()
	case control.AuthorityVerifyStateBackup:
		r := a.authorityReads(q.Scope)
		out.AuthorityVerifyStateBackup, err = r.VerifyStateBackup(ctx, q.BackupPath)
	case control.NativeProviderModels:
		p, ok := providers.Get(q.Name)
		if !ok {
			return out, fmt.Errorf("%w: %s", providers.ErrUnknownProvider, q.Name)
		}
		out.NativeProviderModels, err = cachedProviderModels(ctx, p, q.Binary, worker.New(nativeModelListTimeout, 2*time.Second, 8<<20))
	case control.LocalCodexSkills:
		if a.runtime == nil {
			return out, errControlNoRuntime
		}
		out.LocalCodexSkills, err = a.runtime.ProjectCodexSkills()
	case control.PreviewCodexSkill:
		if a.runtime == nil {
			return out, errControlNoRuntime
		}
		out.PreviewCodexSkill, err = a.runtime.PreviewProjectCodexSkill(q.Name)
	case control.CodexPlugins:
		out.CodexPlugins.Plugins, out.CodexPlugins.Skills, err = a.authorityReads(control.AuthorityScope{}).CodexPlugins(ctx)

	case control.LatestMarshalRun:
		if st == nil {
			return out, errControlNoStore
		}
		out.LatestMarshalRunID, out.LatestMarshalRun, err = st.LatestMarshalRun(ctx, q.ProjectID)
	case control.MarshalDecisions:
		if st == nil {
			return out, errControlNoStore
		}
		out.MarshalDecisions, err = st.MarshalDecisions(ctx, q.RunID)
	case control.MemoryOverview:
		if st == nil {
			return out, errControlNoStore
		}
		out.MemoryOverview, err = st.MemoryOverview(ctx, q.ProjectID, q.Limits)
	case control.MemoryRecord:
		if st == nil {
			return out, errControlNoStore
		}
		out.MemoryRecord, err = st.GetMemoryV2(ctx, q.ProjectID, q.ID)
	case control.ProviderOverview:
		if st == nil {
			return out, errControlNoStore
		}
		out.ProviderOverview, err = st.ProviderOverview(ctx, q.ProjectID, q.At)
	case control.PlanOverview:
		if st == nil {
			return out, errControlNoStore
		}
		out.PlanOverview, err = st.PlanOverview(ctx, q.RunID)
	case control.VerifyOverview:
		if st == nil {
			return out, errControlNoStore
		}
		out.VerifyOverview, err = st.VerifyOverview(ctx, q.RunID)
	case control.SecurityOverview:
		if st == nil {
			return out, errControlNoStore
		}
		out.SecurityOverview, err = st.SecurityOverview(ctx, q.ProjectID, q.RunID)
	case control.ActiveGoal:
		if st == nil {
			return out, errControlNoStore
		}
		out.ActiveGoal, err = st.GetActiveGoalContract(ctx, q.SessionID)
	case control.GoalRevision:
		if st == nil {
			return out, errControlNoStore
		}
		out.GoalRevision, err = st.GetGoalContract(ctx, q.ID, q.Revision)
	case control.Budget:
		if st == nil {
			return out, errControlNoStore
		}
		out.Budget, err = st.GetBudgetTracker(ctx, q.SessionID, q.GoalID, q.Revision)
	case control.GoalTermination:
		if st == nil {
			return out, errControlNoStore
		}
		out.GoalTermination, err = st.GetGoalTermination(ctx, q.SessionID, q.GoalID, q.Revision)
	case control.ActiveLease:
		if st == nil {
			return out, errControlNoStore
		}
		out.ActiveLease, err = st.ActiveLease(ctx, q.TaskID)
	case control.Grant:
		if st == nil {
			return out, errControlNoStore
		}
		out.Grant, err = st.GetRoleBinding(ctx, q.ID)
	case control.SchemaVersion:
		if st == nil {
			return out, errControlNoStore
		}
		out.SchemaVersion, err = st.SchemaVersion(ctx)
	case control.ObjectCount:
		if st == nil {
			return out, errControlNoStore
		}
		out.ObjectCount, err = st.Count(ctx, q.Table)
	case control.Settings:
		if st == nil {
			return out, errControlNoStore
		}
		out.Settings, err = readControlSettings(ctx, st, q.ProjectID, q.Root)
	case control.ExecutionPlan:
		if a.runtime == nil {
			return out, errControlNoRuntime
		}
		out.ExecutionPlan, err = a.runtime.Plans().Current(ctx, q.ProjectID)
	case control.Tasks:
		if a.runtime == nil {
			return out, errControlNoRuntime
		}
		out.Tasks, err = a.runtime.Tasks(ctx)
	case control.Agents:
		if a.runtime == nil {
			return out, errControlNoRuntime
		}
		out.Agents, err = a.runtime.Agents(ctx)
	case control.Artifacts:
		if a.runtime == nil {
			return out, errControlNoRuntime
		}
		out.Artifacts, err = a.runtime.Artifacts(ctx)
	case control.Events:
		if a.runtime == nil {
			return out, errControlNoRuntime
		}
		out.Events, err = a.runtime.Events(ctx)
	case control.ExecutionRuns:
		if a.runtime == nil {
			return out, errControlNoRuntime
		}
		out.ExecutionRuns, err = a.runtime.Execution().ListRuns(ctx)
	case control.CodexModelPreference:
		if a.runtime == nil {
			return out, errControlNoRuntime
		}
		out.CodexModelPreference, err = a.runtime.CodexModelPreference(ctx)
	case control.ClaudeModelPreference:
		if a.runtime == nil {
			return out, errControlNoRuntime
		}
		out.ClaudeModelPreference, err = a.runtime.ClaudeModelPreference(ctx)
	case control.ProviderModels:
		if a.runtime == nil {
			return out, errControlNoRuntime
		}
		out.ProviderModels, err = a.providerModels(ctx, q.Name)
	case control.Integrity:
		if st == nil {
			return out, errControlNoStore
		}
		ctx, cancel := context.WithTimeout(ctx, store.DiagnosticTimeout)
		defer cancel()
		err = st.Integrity(ctx)
	case control.QuickCheck:
		if st == nil {
			return out, errControlNoStore
		}
		err = st.QuickCheck(ctx)
	case control.AuthorityGetRun:
		r := a.authorityReads(q.Scope)
		out.AuthorityGetRun, err = r.GetRun(ctx, q.RunID)
	case control.AuthorityCurrentRunID:
		r := a.authorityReads(q.Scope)
		out.AuthorityCurrentRunID, err = r.CurrentRunID(ctx)
	case control.AuthorityTask:
		r := a.authorityReads(q.Scope)
		out.AuthorityTask, err = r.Task(ctx, q.TaskID)
	case control.AuthorityPendingApprovals:
		r := a.authorityReads(q.Scope)
		out.AuthorityPendingApprovals, err = r.PendingApprovals(ctx)
	case control.AuthorityResolvedApprovals:
		r := a.authorityReads(q.Scope)
		out.AuthorityResolvedApprovals, err = r.ResolvedApprovals(ctx)
	case control.AuthorityApproval:
		r := a.authorityReads(q.Scope)
		out.AuthorityApproval, err = r.Approval(ctx, q.ApprovalID)
	case control.AuthorityCurrentPlan:
		r := a.authorityReads(q.Scope)
		out.AuthorityCurrentPlan, err = r.CurrentPlan(ctx)
	case control.AuthorityCheckpoint:
		r := a.authorityReads(q.Scope)
		out.AuthorityCheckpoint, err = r.Checkpoint(ctx, q.CheckpointID)
	case control.AuthorityCheckpoints:
		r := a.authorityReads(q.Scope)
		out.AuthorityCheckpoints, err = r.Checkpoints(ctx)
	case control.AuthorityActiveCanaries:
		r := a.authorityReads(q.Scope)
		out.AuthorityActiveCanaries, err = r.ActiveCanaries(ctx)
	case control.AuthorityCanary:
		r := a.authorityReads(q.Scope)
		out.AuthorityCanary, err = r.Canary(ctx, q.CanaryID)
	case control.AuthorityExecutionPlan:
		r := a.authorityReads(q.Scope)
		out.AuthorityExecutionPlan, err = r.ExecutionPlan(ctx)
	case control.AuthorityVerification:
		r := a.authorityReads(q.Scope)
		out.AuthorityVerification, err = r.Verification(ctx, q.SessionID)
	case control.AuthorityCurrentVerification:
		r := a.authorityReads(q.Scope)
		out.AuthorityCurrentVerification, err = r.CurrentVerification(ctx)
	case control.AuthorityAttestation:
		r := a.authorityReads(q.Scope)
		out.AuthorityAttestation, err = r.Attestation(ctx, q.SessionID)
	case control.AuthorityPlanTasks:
		r := a.authorityReads(q.Scope)
		out.AuthorityPlanTasks, err = r.PlanTasks(ctx)
	case control.AuthorityMemoryRecord:
		r := a.authorityReads(q.Scope)
		out.AuthorityMemoryRecord, err = r.MemoryRecord(ctx, q.MemoryID)
	case control.AuthorityRecallRecent:
		r := a.authorityReads(q.Scope)
		out.AuthorityRecallRecent, err = r.RecallRecent(ctx, q.Limit)
	case control.AuthorityRuntimeStatus:
		r := a.authorityReads(q.Scope)
		out.AuthorityRuntimeStatus, err = r.RuntimeStatus(ctx)
	case control.AuthorityCollectResources:
		r := a.authorityReads(q.Scope)
		out.AuthorityCollectResources, err = r.CollectResources(ctx)
	case control.AuthorityTokenMetadata:
		r := a.authorityReads(q.Scope)
		out.AuthorityTokenMetadata, err = r.TokenMetadata(ctx)
	case control.AuthorityCodexHealth:
		r := a.authorityReads(q.Scope)
		out.AuthorityCodexHealth, err = r.CodexHealth(ctx)
	case control.AuthorityCodexDoctor:
		r := a.authorityReads(q.Scope)
		out.AuthorityCodexDoctor, err = r.CodexDoctor(ctx)
	case control.AuthorityClaudeHealth:
		r := a.authorityReads(q.Scope)
		out.AuthorityClaudeHealth, err = r.ClaudeHealth(ctx)
	case control.AuthorityClaudeDoctor:
		r := a.authorityReads(q.Scope)
		out.AuthorityClaudeDoctor, err = r.ClaudeDoctor(ctx)
	case control.AuthorityCodexSessions:
		r := a.authorityReads(q.Scope)
		out.AuthorityCodexSessions, err = r.CodexSessions(ctx)
	case control.AuthorityClaudeSessions:
		r := a.authorityReads(q.Scope)
		out.AuthorityClaudeSessions, err = r.ClaudeSessions(ctx)
	case control.AuthorityGoalProgress:
		r := a.authorityReads(q.Scope)
		out.AuthorityGoalProgress, err = r.GoalProgress(ctx)
	case control.AuthorityDefaultCodexDispatchAgent:
		r := a.authorityReads(q.Scope)
		out.AuthorityDefaultCodexDispatchAgent, err = r.DefaultCodexDispatchAgent(ctx)
	case control.AuthorityDefaultClaudeDispatchAgent:
		r := a.authorityReads(q.Scope)
		out.AuthorityDefaultClaudeDispatchAgent, err = r.DefaultClaudeDispatchAgent(ctx)
	case control.AuthoritySelectedCodexModel:
		r := a.authorityReads(q.Scope)
		out.AuthoritySelectedCodexModel, err = r.SelectedCodexModel(ctx)
	case control.AuthoritySelectedClaudeModel:
		r := a.authorityReads(q.Scope)
		out.AuthoritySelectedClaudeModel, err = r.SelectedClaudeModel(ctx)
	default:
		return out, model.ErrInvalid
	}

	out.AuthorityApproval = copyQueryApproval(out.AuthorityApproval)
	for i, p := range out.AuthorityPendingApprovals {
		out.AuthorityPendingApprovals[i] = copyQueryApproval(p)
	}
	for i, p := range out.AuthorityResolvedApprovals {
		out.AuthorityResolvedApprovals[i] = copyQueryApproval(p)
	}
	return out, err
}
func copyQueryApproval(p *execution.RuntimeApproval) *execution.RuntimeApproval {
	if p == nil {
		return nil
	}
	v := *p
	if p.RevokedAt != nil {
		at := *p.RevokedAt
		v.RevokedAt = &at
	}
	if p.ResolvedAt != nil {
		at := *p.ResolvedAt
		v.ResolvedAt = &at
	}
	if p.ExpiresAt != nil {
		at := *p.ExpiresAt
		v.ExpiresAt = &at
	}
	return &v
}

var errControlNoStore = errors.New("no store is attached")
var errControlNoRuntime = control.ErrNoRuntime

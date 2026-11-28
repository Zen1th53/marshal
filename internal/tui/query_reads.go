package tui

import (
	"context"

	"github.com/Zen1th53/marshal/internal/adapter/providers"
	"github.com/Zen1th53/marshal/internal/app"
	"github.com/Zen1th53/marshal/internal/app/control"
	"github.com/Zen1th53/marshal/internal/authz"
	"github.com/Zen1th53/marshal/internal/events"
	"github.com/Zen1th53/marshal/internal/execution"
	"github.com/Zen1th53/marshal/internal/marshal"
	"github.com/Zen1th53/marshal/internal/model"
	"github.com/Zen1th53/marshal/internal/plan"
	"github.com/Zen1th53/marshal/internal/settingscatalog"
	"github.com/Zen1th53/marshal/internal/viewdata"
)

type snapshotClient interface {
	Snapshot(context.Context, control.Query) (control.Snapshot, error)
}
type queryReader struct{ client snapshotClient }

func (r queryReader) MemoryOverview(ctx context.Context, q control.MemoryOverview) (viewdata.MemoryOverview, error) {
	s, e := r.client.Snapshot(ctx, q)
	return s.MemoryOverview, e
}
func (r queryReader) MemoryRecord(ctx context.Context, q control.MemoryRecord) (model.MemoryRecordV2, error) {
	s, e := r.client.Snapshot(ctx, q)
	return s.MemoryRecord, e
}
func (r queryReader) ProviderOverview(ctx context.Context, q control.ProviderOverview) ([]viewdata.ProviderStatus, error) {
	s, e := r.client.Snapshot(ctx, q)
	return s.ProviderOverview, e
}
func (r queryReader) PlanOverview(ctx context.Context, q control.PlanOverview) (viewdata.PlanOverview, error) {
	s, e := r.client.Snapshot(ctx, q)
	return s.PlanOverview, e
}
func (r queryReader) VerifyOverview(ctx context.Context, q control.VerifyOverview) (viewdata.VerifyOverview, error) {
	s, e := r.client.Snapshot(ctx, q)
	return s.VerifyOverview, e
}
func (r queryReader) SecurityOverview(ctx context.Context, q control.SecurityOverview) (viewdata.SecurityOverview, error) {
	s, e := r.client.Snapshot(ctx, q)
	return s.SecurityOverview, e
}
func (r queryReader) ActiveGoal(ctx context.Context, q control.ActiveGoal) (model.GoalContract, error) {
	s, e := r.client.Snapshot(ctx, q)
	return s.ActiveGoal, e
}
func (r queryReader) GoalRevision(ctx context.Context, q control.GoalRevision) (model.GoalContract, error) {
	s, e := r.client.Snapshot(ctx, q)
	return s.GoalRevision, e
}
func (r queryReader) Budget(ctx context.Context, q control.Budget) (*model.ConsumedBudget, error) {
	s, e := r.client.Snapshot(ctx, q)
	return s.Budget, e
}
func (r queryReader) GoalTermination(ctx context.Context, q control.GoalTermination) (*model.GoalTermination, error) {
	s, e := r.client.Snapshot(ctx, q)
	return s.GoalTermination, e
}
func (r queryReader) ActiveLease(ctx context.Context, q control.ActiveLease) (model.ActiveLease, error) {
	s, e := r.client.Snapshot(ctx, q)
	return s.ActiveLease, e
}
func (r queryReader) Grant(ctx context.Context, q control.Grant) (authz.RoleBinding, error) {
	s, e := r.client.Snapshot(ctx, q)
	return s.Grant, e
}
func (r queryReader) SchemaVersion(ctx context.Context, q control.SchemaVersion) (int, error) {
	s, e := r.client.Snapshot(ctx, q)
	return s.SchemaVersion, e
}
func (r queryReader) ObjectCount(ctx context.Context, q control.ObjectCount) (int, error) {
	s, e := r.client.Snapshot(ctx, q)
	return s.ObjectCount, e
}
func (r queryReader) Settings(ctx context.Context, q control.Settings) (settingscatalog.Snapshot, error) {
	s, e := r.client.Snapshot(ctx, q)
	return s.Settings, e
}
func (r queryReader) ExecutionPlan(ctx context.Context, q control.ExecutionPlan) (plan.ExecutionPlan, error) {
	s, e := r.client.Snapshot(ctx, q)
	return s.ExecutionPlan, e
}
func (r queryReader) Tasks(ctx context.Context, q control.Tasks) ([]model.Task, error) {
	s, e := r.client.Snapshot(ctx, q)
	return s.Tasks, e
}
func (r queryReader) Agents(ctx context.Context, q control.Agents) ([]model.Agent, error) {
	s, e := r.client.Snapshot(ctx, q)
	return s.Agents, e
}
func (r queryReader) Artifacts(ctx context.Context, q control.Artifacts) ([]model.Artifact, error) {
	s, e := r.client.Snapshot(ctx, q)
	return s.Artifacts, e
}
func (r queryReader) Events(ctx context.Context, q control.Events) ([]model.Event, error) {
	s, e := r.client.Snapshot(ctx, q)
	return s.Events, e
}
func (r queryReader) ExecutionRuns(ctx context.Context, q control.ExecutionRuns) ([]execution.ExecutionRun, error) {
	s, e := r.client.Snapshot(ctx, q)
	return s.ExecutionRuns, e
}
func (r queryReader) CodexModelPreference(ctx context.Context, q control.CodexModelPreference) (model.ExecutionModelPreference, error) {
	s, e := r.client.Snapshot(ctx, q)
	return s.CodexModelPreference, e
}
func (r queryReader) ClaudeModelPreference(ctx context.Context, q control.ClaudeModelPreference) (model.ExecutionModelPreference, error) {
	s, e := r.client.Snapshot(ctx, q)
	return s.ClaudeModelPreference, e
}
func (r queryReader) ProviderModels(ctx context.Context, q control.ProviderModels) (providers.Catalog, error) {
	s, e := r.client.Snapshot(ctx, q)
	return s.ProviderModels, e
}
func (w *Workspace) queryReads() queryReader {
	return queryReader{app.NewStoreControlAdapter(w.runtime, w.store)}
}
func (a *runtimeControlAuthority) queryReads() queryReader {
	if a == nil {
		return queryReader{app.NewControlAdapter(nil)}
	}
	return queryReader{app.NewStoreControlAdapter(a.runtime, a.store)}
}

func (a *runtimeControlAuthority) queryScope() control.AuthorityScope {
	if a == nil {
		return control.AuthorityScope{}
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	return control.AuthorityScope{SessionID: a.sessionID, ProjectID: a.projectID, CurrentRun: a.currentRun}
}

func (r queryReader) GetActiveGoalContract(ctx context.Context, session string) (model.GoalContract, error) {
	return r.ActiveGoal(ctx, control.ActiveGoal{SessionID: session})
}
func (r queryReader) LatestMarshalRun(ctx context.Context, project string) (string, viewdata.MarshalRecord[marshal.Run], error) {
	s, e := r.client.Snapshot(ctx, control.LatestMarshalRun{ProjectID: project})
	return s.LatestMarshalRunID, s.LatestMarshalRun, e
}
func (r queryReader) MarshalDecisions(ctx context.Context, id string) ([]events.Event, error) {
	s, e := r.client.Snapshot(ctx, control.MarshalDecisions{RunID: id})
	return s.MarshalDecisions, e
}

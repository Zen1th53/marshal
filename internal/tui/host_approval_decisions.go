package tui

import (
	"context"

	"github.com/Zen1th53/marshal/internal/app"
	"github.com/Zen1th53/marshal/internal/app/control"
)

func (a *runtimeControlAuthority) submitApprovalDecision(ctx context.Context, input app.ApprovalDecision) (app.DecisionRecord, error) {
	if a.mutationClient == nil {
		return a.runtime.CommandDecideApproval(ctx, input)
	}
	e := input.Envelope
	receipt, err := a.mutationClient.Submit(ctx, control.Command{RequestID: e.IdempotencyKey, IdempotencyKey: e.IdempotencyKey, ProjectID: e.ProjectID, SessionID: e.SessionID, TargetID: e.TargetID, ExpectedRevision: e.ExpectedVersion, Operation: control.ApprovalDecide{Digest: input.Digest, Approve: input.Approve, Reason: input.Reason}})
	d := receipt.Decision
	return app.DecisionRecord{ID: d.ID, Kind: d.Kind, Status: d.Status, Version: d.Version}, err
}

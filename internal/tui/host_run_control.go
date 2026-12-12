package tui

import (
	"context"

	"github.com/Zen1th53/marshal/internal/app"
	"github.com/Zen1th53/marshal/internal/app/control"
	"github.com/Zen1th53/marshal/internal/execution"
	"github.com/Zen1th53/marshal/internal/model"
)

func (a *runtimeControlAuthority) submitRunControl(ctx context.Context, e app.CommandEnvelope, operation string) (execution.RunControlResult, error) {
	if a.mutationClient == nil {
		return a.runtime.CommandRunControl(ctx, e, operation)
	}
	var op control.Operation
	switch operation {
	case "pause":
		op = control.RunPause{}
	case "interrupt":
		op = control.RunInterrupt{}
	case "resume":
		op = control.RunResume{}
	case "cancel":
		op = control.RunStop{}
	default:
		return execution.RunControlResult{}, model.ErrInvalid
	}
	receipt, err := a.mutationClient.Submit(ctx, control.Command{RequestID: e.IdempotencyKey, IdempotencyKey: e.IdempotencyKey, ProjectID: e.ProjectID, SessionID: e.SessionID, TargetID: e.TargetID, ExpectedRevision: e.ExpectedVersion, Operation: op})
	return execution.RunControlResult{Run: execution.ExecutionRun{State: execution.RunState(receipt.RunState), Version: receipt.Revision}, Executing: receipt.RunExecuting}, err
}

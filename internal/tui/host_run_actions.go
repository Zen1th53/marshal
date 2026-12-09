package tui

import (
	"context"

	"github.com/Zen1th53/marshal/internal/app"
	"github.com/Zen1th53/marshal/internal/app/control"
	"github.com/Zen1th53/marshal/internal/marshal"
)

func (w *Workspace) submitMarshalRunAction(service *app.MarshalService, ctx context.Context, e app.CommandEnvelope, input app.RunCommandInput) (marshal.RunCommand, error) {
	if w.executionClient == nil {
		return service.CommandRun(ctx, e, input)
	}
	if w.executionHost != nil {
		if err := w.executionHost.BindMarshal(e.SessionID, service); err != nil {
			return marshal.RunCommand{}, err
		}
	}
	receipt, err := w.executionClient.Submit(ctx, control.Command{RequestID: e.IdempotencyKey, IdempotencyKey: e.IdempotencyKey, ProjectID: e.ProjectID, SessionID: e.SessionID, TargetID: e.TargetID, ExpectedRevision: e.ExpectedVersion, Operation: control.MarshalRunAction{Action: input.Operation, TaskID: input.TaskID, Worker: input.Worker, Reason: input.Reason, FreshSession: input.FreshSession, SelfApproved: input.SelfApproved, TaskDigest: input.TaskDigest}})
	return receipt.RunCommand, err
}

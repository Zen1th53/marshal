package app

import (
	"context"

	"github.com/Zen1th53/marshal/internal/app/control"
	"github.com/Zen1th53/marshal/internal/model"
)

func (h *ExecutionHost) submitRunAction(ctx context.Context, c control.Command, op control.MarshalRunAction) (control.Receipt, error) {
	if c.RequestID == "" || c.IdempotencyKey == "" || c.SessionID == "" {
		return control.Receipt{}, model.ErrInvalid
	}
	h.mu.Lock()
	service := h.services[c.SessionID]
	h.mu.Unlock()
	if service == nil {
		// Nothing has run this order in the host yet, as with an order of Manual
		// that waits for its owner. The command finds it by its number.
		if service = h.runtime.Marshal(); service == nil {
			return control.Receipt{}, model.ErrUnavailable
		}
	}
	result, err := service.CommandRun(ctx, CommandEnvelope{ProjectID: c.ProjectID, SessionID: c.SessionID, TargetID: c.TargetID, ExpectedVersion: c.ExpectedRevision, IdempotencyKey: c.IdempotencyKey}, RunCommandInput{Operation: op.Action, TaskID: op.TaskID, Worker: op.Worker, Reason: op.Reason, TaskDigest: op.TaskDigest, FreshSession: op.FreshSession, SelfApproved: op.SelfApproved})
	if err != nil {
		return control.Receipt{}, err
	}
	receipt := control.Receipt{RequestID: c.RequestID, TargetID: c.SessionID, Revision: result.Revision, State: control.Completed, RunCommand: result}
	if result.State == "queued" {
		receipt.State = control.Accepted
	} else if result.State == "refused" || result.State == "held" {
		receipt.State = control.Failed
	}
	h.ControlAdapter.mu.Lock()
	h.ControlAdapter.receipts[c.RequestID] = receipt
	h.ControlAdapter.mu.Unlock()
	h.hub.Publish(c.SessionID, result.Revision)
	return receipt, nil
}

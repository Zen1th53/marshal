package app

import (
	"context"

	"github.com/Zen1th53/marshal/internal/app/control"
	"github.com/Zen1th53/marshal/internal/model"
)

func (h *ExecutionHost) submitApprovalDecision(ctx context.Context, c control.Command, op control.ApprovalDecide) (control.Receipt, error) {
	if c.RequestID == "" || c.IdempotencyKey == "" {
		return control.Receipt{}, model.ErrInvalid
	}
	result, err := h.runtime.CommandDecideApproval(ctx, ApprovalDecision{Envelope: CommandEnvelope{ProjectID: c.ProjectID, SessionID: c.SessionID, TargetID: c.TargetID, ExpectedVersion: c.ExpectedRevision, IdempotencyKey: c.IdempotencyKey}, Digest: op.Digest, Approve: op.Approve, Reason: op.Reason})
	if err != nil {
		return control.Receipt{}, err
	}
	receipt := control.Receipt{RequestID: c.RequestID, TargetID: c.TargetID, Revision: result.Version, State: control.Completed, Decision: control.DecisionResult{ID: result.ID, Kind: result.Kind, Status: result.Status, Version: result.Version}}
	h.ControlAdapter.mu.Lock()
	h.ControlAdapter.receipts[c.RequestID] = receipt
	h.ControlAdapter.mu.Unlock()
	h.hub.Publish(c.TargetID, result.Version)
	return receipt, nil
}

package app

import (
	"context"

	"github.com/Zen1th53/marshal/internal/app/control"
	"github.com/Zen1th53/marshal/internal/auth"
	"github.com/Zen1th53/marshal/internal/authz"
	"github.com/Zen1th53/marshal/internal/chattransport"
	"github.com/Zen1th53/marshal/internal/model"
)

func (h *ExecutionHost) submitChatSend(ctx context.Context, c control.Command, op control.ChatSend) (control.Receipt, error) {
	p, ok := auth.LocalFromContext(ctx)
	if !ok || ctx.Value(localControlKey{}) != h.runtime || p.ProjectID() != c.ProjectID || c.ProjectID != h.runtime.ProjectIdentity() {
		return control.Receipt{}, authz.ErrDenied
	}
	if err := ctx.Err(); err != nil {
		return control.Receipt{}, err
	}
	if c.RequestID == "" || c.IdempotencyKey == "" || op.TurnID == "" || c.TargetID != op.Launch {
		return control.Receipt{}, model.ErrInvalid
	}
	h.mu.Lock()
	if old, exists := h.commands[c.RequestID]; exists {
		receipt := h.receipts[c.RequestID]
		h.mu.Unlock()
		if old != c {
			return control.Receipt{}, model.ErrConflict
		}
		return receipt, nil
	}
	// A lost or failed send is held for inspection, never blindly resent.
	receipt := control.Receipt{RequestID: c.RequestID, TargetID: c.TargetID, State: control.Accepted}
	h.commands[c.RequestID], h.receipts[c.RequestID] = c, receipt
	h.mu.Unlock()
	err := h.brokers.DeliverBrokerTurn(ctx, op.Launch, op.Owner, op.Provider, op.Session, chattransport.Turn{ID: op.TurnID, Text: op.Text})
	receipt.State = control.Completed
	if err != nil {
		receipt.State = control.Failed
	}
	h.mu.Lock()
	h.receipts[c.RequestID] = receipt
	h.mu.Unlock()
	h.hub.Publish(c.TargetID, 0)
	return receipt, err
}

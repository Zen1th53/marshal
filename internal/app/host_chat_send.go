package app

import (
	"context"
	"encoding/json"

	"github.com/Zen1th53/marshal/internal/app/control"
	"github.com/Zen1th53/marshal/internal/auth"
	"github.com/Zen1th53/marshal/internal/authz"
	"github.com/Zen1th53/marshal/internal/chattransport"
	"github.com/Zen1th53/marshal/internal/model"
)

func (h *ExecutionHost) submitChatSend(ctx context.Context, c control.Command, op control.ChatSend) (control.Receipt, error) {
	if op.TurnID == "" || c.TargetID != op.Launch {
		return control.Receipt{}, model.ErrInvalid
	}
	return h.submitChatDelivery(ctx, c, func() error {
		return h.brokers.DeliverBrokerTurn(ctx, op.Launch, op.Owner, op.Provider, op.Session, chattransport.Turn{ID: op.TurnID, Text: op.Text})
	})
}

func (h *ExecutionHost) submitChatDecision(ctx context.Context, c control.Command, op control.ChatDecide) (control.Receipt, error) {
	if op.AskID == "" || c.TargetID != op.Launch || (op.Input != "" && !json.Valid([]byte(op.Input))) {
		return control.Receipt{}, model.ErrInvalid
	}
	return h.submitChatDelivery(ctx, c, func() error {
		ask := chattransport.PermissionAsk{ID: op.AskID, Provider: op.AskProvider, ToolName: op.ToolName, Input: json.RawMessage(op.Input), Summary: op.Summary}
		return h.brokers.DeliverBrokerDecision(ctx, op.Launch, op.Owner, op.Provider, op.Session, ask, chattransport.Decision{Allow: op.Allow, Message: op.Message})
	})
}

func (h *ExecutionHost) submitChatDelivery(ctx context.Context, c control.Command, deliver func() error) (control.Receipt, error) {
	p, ok := auth.LocalFromContext(ctx)
	if !ok || ctx.Value(localControlKey{}) != h.runtime || p.ProjectID() != c.ProjectID || c.ProjectID != h.runtime.ProjectIdentity() {
		return control.Receipt{}, authz.ErrDenied
	}
	if err := ctx.Err(); err != nil {
		return control.Receipt{}, err
	}
	if c.RequestID == "" || c.IdempotencyKey == "" {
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
	err := deliver()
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

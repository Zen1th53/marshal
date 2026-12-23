package app

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/Zen1th53/marshal/internal/app/control"
	"github.com/Zen1th53/marshal/internal/auth"
	"github.com/Zen1th53/marshal/internal/authz"
	"github.com/Zen1th53/marshal/internal/chattransport"
	"github.com/Zen1th53/marshal/internal/hostlog"
	"github.com/Zen1th53/marshal/internal/model"
)

func (h *ExecutionHost) submitChatSend(ctx context.Context, c control.Command, op control.ChatSend) (control.Receipt, error) {
	if op.Launch == "" && op.Session != "" {
		return h.submitSessionSend(ctx, c, op)
	}
	if op.TurnID == "" || c.TargetID != op.Launch {
		return control.Receipt{}, model.ErrInvalid
	}
	if op.Attachments != "" {
		return control.Receipt{}, fmt.Errorf("%w: this chat takes no pictures", model.ErrInvalid)
	}
	return h.submitChatDelivery(ctx, c, func() error {
		return h.brokers.DeliverBrokerTurn(ctx, op.Launch, op.Owner, op.Provider, op.Session, chattransport.Turn{ID: op.TurnID, Text: op.Text})
	})
}

// maxChatAttachments is what one message can carry.
const maxChatAttachments = 8

// submitSessionSend saves a message to a conversation of this host. The journal
// keeps it from being sent twice, so a repeated command is answered with the
// present state of the message.
func (h *ExecutionHost) submitSessionSend(ctx context.Context, c control.Command, op control.ChatSend) (control.Receipt, error) {
	if op.TurnID == "" || c.TargetID != op.Session {
		return control.Receipt{}, model.ErrInvalid
	}
	if err := h.checkChatCaller(ctx, c); err != nil {
		return control.Receipt{}, err
	}
	var pictures []string
	if op.Attachments != "" {
		pictures = strings.Split(op.Attachments, ",")
	}
	if len(pictures) > maxChatAttachments {
		return control.Receipt{}, fmt.Errorf("%w: a message takes at most %d pictures", model.ErrInvalid, maxChatAttachments)
	}
	session, err := h.Sessions().Session(op.Session)
	if err != nil {
		return control.Receipt{}, err
	}
	if op.Provider != "" && op.Provider != session.provider {
		return control.Receipt{}, fmt.Errorf("%w: this conversation belongs to another provider", model.ErrConflict)
	}
	h.mu.Lock()
	old, exists := h.commands[c.RequestID]
	h.mu.Unlock()
	if exists && old != c {
		return control.Receipt{}, model.ErrConflict
	}
	saved, err := session.Send(ctx, HostMessage{ID: op.TurnID, Text: op.Text, Pictures: pictures})
	if err != nil {
		// Nothing was saved, so the same command can be tried again.
		return control.Receipt{}, hostSessionError(err)
	}
	receipt := control.Receipt{RequestID: c.RequestID, TargetID: c.TargetID, State: control.Accepted}
	switch saved.State {
	case hostlog.MessageCompleted, hostlog.MessageArrived, hostlog.MessageResent:
		receipt.State = control.Completed
	case hostlog.MessageRefused, hostlog.MessageInterrupted, hostlog.MessageWithdrawn:
		receipt.State = control.Failed
	}
	h.mu.Lock()
	if _, known := h.commands[c.RequestID]; !known {
		h.rememberAnsweredLocked(c.RequestID, time.Now())
	}
	h.commands[c.RequestID], h.receipts[c.RequestID] = c, receipt
	h.mu.Unlock()
	return receipt, nil
}

// submitSessionDecision answers a request of a provider in a conversation.
func (h *ExecutionHost) submitSessionDecision(ctx context.Context, c control.Command, op control.ChatDecide) (control.Receipt, error) {
	if op.AskID == "" || c.TargetID != op.Session {
		return control.Receipt{}, model.ErrInvalid
	}
	session, err := h.Sessions().Session(op.Session)
	if err != nil {
		return control.Receipt{}, err
	}
	return h.submitChatDelivery(ctx, c, func() error {
		answer := HostAnswer{ID: op.AskID, Allow: op.Allow, Message: op.Message}
		asks := session.Asks()
		if at := slices.IndexFunc(asks, func(a HostAsk) bool { return a.Decision.ID == op.AskID }); at >= 0 {
			ask := asks[at].Seen
			// What the client showed has to be what the provider asks for.
			if op.ToolName != "" && op.ToolName != ask.Ask.ToolName || op.Input != "" && !sameJSON(op.Input, ask.Ask.Input) {
				return fmt.Errorf("%w: the request is not the one that was shown", model.ErrConflict)
			}
			if len(ask.Questions) > 0 && op.Allow {
				if err := json.Unmarshal([]byte(op.Message), &answer.Answers); err != nil {
					return fmt.Errorf("%w: the answers cannot be read", model.ErrInvalid)
				}
				answer.Message = ""
			}
		}
		return hostSessionError(session.Decide(ctx, answer))
	})
}

func sameJSON(shown string, asked json.RawMessage) bool {
	var a, b bytes.Buffer
	return json.Compact(&a, []byte(shown)) == nil && json.Compact(&b, asked) == nil && bytes.Equal(a.Bytes(), b.Bytes())
}

func (h *ExecutionHost) submitChatDecision(ctx context.Context, c control.Command, op control.ChatDecide) (control.Receipt, error) {
	if op.Launch == "" && op.Session != "" {
		return h.submitSessionDecision(ctx, c, op)
	}
	if op.AskID == "" || c.TargetID != op.Launch || (op.Input != "" && !json.Valid([]byte(op.Input))) {
		return control.Receipt{}, model.ErrInvalid
	}
	return h.submitChatDelivery(ctx, c, func() error {
		ask := chattransport.PermissionAsk{ID: op.AskID, Provider: op.AskProvider, ToolName: op.ToolName, Input: json.RawMessage(op.Input), Summary: op.Summary}
		return h.brokers.DeliverBrokerDecision(ctx, op.Launch, op.Owner, op.Provider, op.Session, ask, chattransport.Decision{Allow: op.Allow, Message: op.Message})
	})
}

// checkChatCaller lets only the owner of this project through.
func (h *ExecutionHost) checkChatCaller(ctx context.Context, c control.Command) error {
	p, ok := auth.LocalFromContext(ctx)
	if !ok || ctx.Value(localControlKey{}) != h.runtime || p.ProjectID() != c.ProjectID || c.ProjectID != h.runtime.ProjectIdentity() {
		return authz.ErrDenied
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	if c.RequestID == "" || c.IdempotencyKey == "" {
		return model.ErrInvalid
	}
	return nil
}

func (h *ExecutionHost) submitChatDelivery(ctx context.Context, c control.Command, deliver func() error) (control.Receipt, error) {
	if err := h.checkChatCaller(ctx, c); err != nil {
		return control.Receipt{}, err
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
	h.rememberAnsweredLocked(c.RequestID, time.Now())
	h.mu.Unlock()
	h.hub.Publish(c.TargetID, 0)
	return receipt, err
}

package app

import (
	"context"
	"os"
	"sort"

	"github.com/Zen1th53/marshal/internal/permission"
)

type hostProposalDecision struct {
	request                  permission.Request
	allow                    bool
	source                   string
	owner, provider, session string
	delivered                bool
	applicationErr           error
}

// QueuePermission retains admitted requests independently of terminal clients.
// The canonical journal is bound before publishing a pending decision.
func (h *ExecutionHost) QueuePermission(req permission.Request) error {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.closed {
		return os.ErrClosed
	}
	bound, settled, err := h.runtime.AdmitPermissionRequest(context.Background(), req)
	if err != nil || settled {
		return err
	}
	if h.permissions == nil {
		h.permissions = make(map[string]permission.Request)
	}
	if bound.IsSettingRaise() && bound.ProposalID != "" {
		for key, pending := range h.permissions {
			if pending.IsSettingProposal() && pending.ProposalID == bound.ProposalID && key != bound.Key() {
				delete(h.permissions, key)
			}
		}
	}
	if _, pending := h.permissions[bound.Key()]; pending && bound.ReadOncePath != "" {
		return nil
	}
	h.permissions[bound.Key()] = bound
	h.hub.Publish("permissions", 0)
	return nil
}

// PendingPermissions returns value copies for a replacement decision surface.
func (h *ExecutionHost) PendingPermissions() []permission.Request {
	h.mu.Lock()
	defer h.mu.Unlock()
	out := h.runtime.PendingOwnerDeliveries()
	for _, req := range h.permissions {
		out = append(out, req)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Key() < out[j].Key() })
	return out
}

// ResolvePermission removes a request only after the decision path finishes.
func (h *ExecutionHost) ResolvePermission(key string) {
	h.mu.Lock()
	_, waited := h.permissions[key]
	delete(h.permissions, key)
	h.mu.Unlock()
	if waited {
		h.hub.Publish("permissions", 0)
	}
}

// ProposalDecisionDelivered reports whether this exact request's outcome reached
// its retained receiver. A failed application can still have completed delivery.
func (h *ExecutionHost) ProposalDecisionDelivered(req permission.Request) bool {
	h.mu.Lock()
	defer h.mu.Unlock()
	decision, ok := h.proposalDecisions[req.ProposalID]
	return ok && decision.request == req && decision.delivered
}

// lockPermissionDecision keeps application and delivery serialized while a
// disconnected caller can stop waiting for an earlier provider delivery.
func (h *ExecutionHost) lockPermissionDecision(ctx context.Context) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	select {
	case h.permissionDecisionSlot <- struct{}{}:
		if err := ctx.Err(); err != nil {
			<-h.permissionDecisionSlot
			return err
		}
		return nil
	case <-ctx.Done():
		return ctx.Err()
	case <-h.done:
		return os.ErrClosed
	}
}

func (h *ExecutionHost) unlockPermissionDecision() { <-h.permissionDecisionSlot }

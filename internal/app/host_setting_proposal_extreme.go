//go:build !governed

package app

import (
	"context"
	"errors"
	"os"

	"github.com/Zen1th53/marshal/internal/model"
	"github.com/Zen1th53/marshal/internal/permission"
)

func (h *ExecutionHost) submitSettingProposal(ctx context.Context, req permission.Request) error {
	// Serialize with decisions and launch revocation. The proposal adapter
	// holds the launch lease as well, including for terminal-backed sessions.
	b := h.Brokers()
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.closed {
		return os.ErrClosed
	}
	h.mu.Lock()
	closed := h.closed
	h.mu.Unlock()
	if closed {
		return os.ErrClosed
	}
	p, err := h.runtime.store.MCPProposal(ctx, h.runtime.ProjectID(), req.ProposalID)
	if err != nil {
		return err
	}
	if _, hosted := b.hostedLaunches[p.Launch]; hosted {
		t, live := b.transports[p.Launch]
		if !live || t.owner != p.Owner || t.provider != p.Provider {
			return model.ErrNotFound
		}
	}
	req.SourceLaunch, req.SourceOccurrence = p.Launch, p.ID
	h.mu.Lock()
	for _, pending := range h.permissions {
		if pending.ProposalID == p.ID && pending.SourceLaunch == p.Launch && pending.IsSettingRaise() {
			h.mu.Unlock()
			return nil
		}
	}
	h.mu.Unlock()

	if pending, err := h.runtime.PendingSettingRaise(ctx, req); err != nil {
		return err
	} else if pending.IsSettingRaise() {
		return h.QueuePermission(pending)
	}

	service := h.runtime.MCPService(nil)
	started := false
	review, changes, applyErr := h.runtime.ApplyProposedSetting(ctx, req, false, false, func() error {
		_, err := service.BeginProposalApplication(ctx, MCPLaunch{ID: p.Launch}, req)
		started = err == nil
		return err
	})
	if review.IsSettingRaise() {
		return h.QueuePermission(review)
	}
	if !started && applyErr != nil {
		return applyErr
	}
	for _, change := range changes {
		h.hub.Publish(SettingProposalActivity, change.Revision)
	}
	return errors.Join(applyErr, service.FinishProposalApplication(context.WithoutCancel(ctx), req, p, true, applyErr, "setting proposal settled"))
}

//go:build !governed

package app

import (
	"context"
	"errors"
	"fmt"
	"os"

	"github.com/Zen1th53/marshal/internal/auth"
	"github.com/Zen1th53/marshal/internal/authz"
	"github.com/Zen1th53/marshal/internal/chattransport"
	"github.com/Zen1th53/marshal/internal/model"
	"github.com/Zen1th53/marshal/internal/permission"
)

// DecideReadProposal applies a reviewed read request through the host.
func (h *ExecutionHost) DecideReadProposal(ctx context.Context, req permission.Request, allow bool, source string) error {
	if req.Kind != "read" {
		return model.ErrInvalid
	}
	return h.DecideProposalPermission(ctx, req, allow, source)
}

// DecideProposalPermission applies read and memory decisions and delivers their
// outcomes through the retained native receiver, independently of terminal clients.
// Continuations require separate composition. The context must carry the same
// authenticated local authority used by CommandPermission.
func (h *ExecutionHost) DecideProposalPermission(ctx context.Context, req permission.Request, allow bool, source string) error {
	principal, ok := auth.LocalFromContext(ctx)
	if !ok || ctx.Value(localControlKey{}) != h.runtime || principal.ProjectID() != h.runtime.ProjectIdentity() {
		return authz.ErrDenied
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	if (req.Kind != "read" && req.Kind != "memory") || req.ContinuationProvider != "" || req.SourceLaunch == "" || req.ProposalID == "" || req.SourceOccurrence != req.ProposalID {
		return model.ErrInvalid
	}
	h.permissionDecisionMu.Lock()
	defer h.permissionDecisionMu.Unlock()
	h.mu.Lock()
	closed := h.closed
	pending, pendingOK := h.permissions[req.Key()]
	h.mu.Unlock()
	if closed {
		return os.ErrClosed
	}
	decision, decided := h.proposalDecisions[req.ProposalID]
	if decided {
		if decision.request != req || decision.allow != allow || decision.source != source {
			return model.ErrConflict
		}
		if decision.delivered {
			return nil
		}
	} else {
		if !pendingOK || pending != req {
			return model.ErrNotFound
		}
		// Serialize canonical application with launch revocation. Transport I/O
		// below runs outside this lock so shutdown can close a blocked receiver.
		b := h.Brokers()
		b.mu.Lock()
		applyErr := func() error {
			transport, live := b.transports[req.SourceLaunch]
			if b.closed || !live {
				return model.ErrNotFound
			}
			p, err := h.runtime.store.MCPProposal(ctx, h.runtime.ProjectID(), req.ProposalID)
			if err != nil {
				return err
			}
			if p.Launch != req.SourceLaunch || p.Owner != transport.owner || p.Provider != transport.provider {
				return model.ErrConflict
			}
			launch := MCPLaunch{ID: p.Launch, Owner: p.Owner, Provider: p.Provider, Session: transport.transport.SessionID()}
			service := h.runtime.MCPService(nil)
			p, err = service.BeginProposalApplication(ctx, launch, req)
			if err != nil {
				return err
			}
			err = h.runtime.CommandPermission(ctx, req, allow, source)
			finishErr := service.FinishProposalApplication(context.WithoutCancel(ctx), req, p, allow, err, "canonical application completed")
			if err = errors.Join(err, finishErr); err != nil {
				return err
			}
			decision = hostProposalDecision{request: req, allow: allow, source: source, owner: launch.Owner, provider: launch.Provider, session: launch.Session}
			if h.proposalDecisions == nil {
				h.proposalDecisions = make(map[string]hostProposalDecision)
			}
			h.proposalDecisions[req.ProposalID] = decision
			return nil
		}()
		b.mu.Unlock()
		if applyErr != nil {
			return applyErr
		}
	}
	outcome := "declined"
	if allow {
		outcome = "applied"
	}
	turn := chattransport.Turn{ID: "decision:" + req.ProposalID, Text: fmt.Sprintf("## MARSHAL operator popup decision\n\n%s: %s\n", outcome, req.Object)}
	if err := h.Brokers().DeliverBrokerTurn(ctx, req.SourceLaunch, decision.owner, decision.provider, decision.session, turn); err != nil {
		return err
	}
	decision.delivered = true
	h.proposalDecisions[req.ProposalID] = decision
	h.ResolvePermission(req.Key())
	return nil
}

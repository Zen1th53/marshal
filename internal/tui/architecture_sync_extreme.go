//go:build !governed

package tui

import (
	"context"

	"github.com/Zen1th53/marshal/internal/app"
	"github.com/Zen1th53/marshal/internal/archconform"
)

// registerGeneratedRevision writes the next revision of the accepted
// architecture from the code, with no model, and makes it the pending
// architecture: of the live Marshal chat's launch when one is live, so the
// owner's Accept binds to it, otherwise with no chat. allowNew allows every
// use the accepted architecture does not have; without it such a use
// leaves the revision unregistered, for the owner to decide. It accepts
// nothing.
func (w *Workspace) registerGeneratedRevision(ctx context.Context, allowNew bool) (app.GeneratedRevision, error) {
	if w.runtime == nil {
		return app.GeneratedRevision{}, errNoRuntime
	}
	var allow []archconform.Pair
	if allowNew {
		seen, err := w.runtime.ProjectGeneratedRevision(ctx, "", nil)
		if err != nil {
			return seen, err
		}
		for _, use := range seen.NewUses {
			allow = append(allow, use.Pair)
		}
	}
	w.proposalMCP.mu.Lock()
	defer w.proposalMCP.mu.Unlock()
	if l := w.proposalMCP.active; l != nil && w.validateProposalLease(l) == nil {
		out, _, err := w.contractBroker(l).RegisterGeneratedRevision(ctx, brokerLaunch(l), allow)
		return out, err
	}
	return w.runtime.RegisterProjectGeneratedRevision(ctx, allow)
}

//go:build !governed

package tui

import (
	"context"

	"github.com/Zen1th53/marshal/internal/app"
	"github.com/Zen1th53/marshal/internal/store"
)

// ownerPlanGate reports whether a drafted plan waits for the owner's
// approval. The shipped Marshal approves its own plans, so no plan gate
// is shown.
const ownerPlanGate = false

// readPendingContract is the project contract the live Marshal submitted
// that waits for the owner's browser Accept, nil when none does. Without a
// live Marshal launch nothing can bind the owner's Accept, so nothing waits.
func (w *Workspace) readPendingContract(ctx context.Context) (*gateContract, error) {
	w.mu.RLock()
	rt := w.runtime
	w.mu.RUnlock()
	if w.store == nil || rt == nil {
		return nil, nil
	}
	p, found, err := w.pendingReviewContract(ctx, rt)
	if err != nil || !found {
		return nil, err
	}
	return &gateContract{ID: p.ID, Revision: p.Revision, Digest: p.Digest, Purpose: p.Purpose, Submitted: p.Submitted, Launch: p.Launch}, nil
}

// pendingReviewContract includes runtime-generated drafts, which do not
// belong to a planner conversation.
func (w *Workspace) pendingReviewContract(ctx context.Context, rt *app.Runtime) (store.PendingProjectContract, bool, error) {
	binding := rt.ProjectContractBinding()
	// Check local drafts before acquiring the planner lease. A tree check
	// can hold that lock even when the review needs no planner at all.
	for _, launch := range []string{app.SyncLaunch, app.StructureLaunch} {
		if p, found, err := w.store.ReadPendingProjectContract(ctx, binding, launch); err != nil || found {
			return p, found, err
		}
	}
	if launch := w.proposalLaunchID(); launch != "" {
		return w.store.ReadPendingProjectContract(ctx, binding, launch)
	}
	return store.PendingProjectContract{}, false, nil
}

//go:build !governed

package tui

import (
	"context"
	"time"

	"github.com/Zen1th53/marshal/internal/app"
	"github.com/Zen1th53/marshal/internal/store"
)

// reviewRecoveryPace bounds how often an idle Board looks for an
// interrupted architecture draft to offer again.
const reviewRecoveryPace = 10 * time.Second

// ownerPlanGate reports whether a drafted plan waits for the owner's
// approval. The shipped Marshal approves its own plans, so no plan gate
// is shown.
const ownerPlanGate = false

// readPendingContract is the project contract the live Marshal submitted
// that waits for the owner's browser Accept, nil when none does. Without a
// live Marshal launch nothing can bind the owner's Accept, so nothing waits.
func (w *Workspace) readPendingContract(ctx context.Context) (*gateContract, error) {
	if w.attachedWindow() {
		return w.attached.now().Contract, nil // the planner's launch is the host's
	}
	w.mu.RLock()
	rt := w.runtime
	w.mu.RUnlock()
	if w.store == nil || rt == nil {
		return nil, nil
	}
	p, found, err := w.pendingReviewContract(ctx, rt)
	// A draft whose planner was lost (a quit older Marshal, its chat turn
	// interrupted) is offered again for the owner's Accept. Its browser
	// review may be missing, unreadable or shown as withdrawn, so the
	// store's interrupted draft alone decides; the check is paced.
	now := time.Now().UnixNano()
	last := w.reviewRecoveryAt.Load()
	look := err == nil && !found && !w.manualModeSeen.Load()
	w.reviewRecoveryOwed.Store(look && now-last < int64(reviewRecoveryPace))
	if look && now-last >= int64(reviewRecoveryPace) && w.reviewRecoveryAt.CompareAndSwap(last, now) {
		if err = rt.RecoverInterruptedReview(ctx, w.sessionID); err != nil {
			return nil, err
		}
		p, found, err = w.pendingReviewContract(ctx, rt)
	}
	if err != nil || !found {
		return nil, err
	}
	return &gateContract{ID: p.ID, Revision: p.Revision, Digest: p.Digest, Purpose: p.Purpose, Submitted: p.Submitted, Launch: p.Launch}, nil
}

// reviewRecoveryDue reports whether a look that came too soon can be made now.
// The run may have stopped since, and then nothing else asks for it.
func (w *Workspace) reviewRecoveryDue() bool {
	return w.reviewRecoveryOwed.Load() && time.Now().UnixNano()-w.reviewRecoveryAt.Load() >= int64(reviewRecoveryPace)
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

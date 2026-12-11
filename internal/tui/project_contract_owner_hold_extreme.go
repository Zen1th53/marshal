//go:build !governed

package tui

import (
	"context"
	"errors"

	"github.com/Zen1th53/marshal/internal/marshal"
	"github.com/Zen1th53/marshal/internal/permission"
	"github.com/Zen1th53/marshal/internal/store"
)

// holdProjectContractForOwner keeps a project-contract request for the
// owner. Accepting the architecture is the owner's alone, so the request is
// never typed into the Marshal chat as a decision: the Marshal could only
// refuse it, and a refusal was recorded as "declined" although the owner
// declined nothing. The request stays outstanding, so the same request
// queued again (a recovery pass, a relaunch) adds nothing; the owner's
// Accept, on the Board or in the browser, applies the contract directly.
func (w *Workspace) holdProjectContractForOwner(ctx context.Context, req permission.Request) {
	w.permissions.mu.Lock()
	if w.permissions.build.ownerHeld == nil {
		w.permissions.build.ownerHeld = map[string]permission.Request{}
	}
	w.permissions.build.ownerHeld[req.Key()] = req
	if w.permissions.outstanding == nil {
		w.permissions.outstanding = map[string]bool{}
	}
	w.permissions.outstanding[req.Key()] = true
	w.permissions.mu.Unlock()
	// An Accept the owner already gave for exactly this contract (before a
	// chat restart brought the identical draft back) applies it now.
	if _, err := w.applyOwnerAcceptedContract(ctx); err != nil {
		w.logTUIError("apply the owner's architecture Accept", err)
	}
	// A draft already settled (the owner's Accept applied it before this
	// request was routed, or it was replaced) waits for nothing.
	if w.store != nil && req.ProposalID != "" {
		if p, err := w.store.MCPProposal(ctx, w.projectID, req.ProposalID); err == nil && p.State != "admitted" {
			w.releaseOwnerHeld(req.Key())
		}
	}
	w.refreshGatesSoon()
	w.requestRepaint()
}

// applyOwnerAcceptedContract makes active the project contract the owner
// accepted (the recorded browser: instruction of exactly that revision and
// digest), with every check an acceptance makes. applied is false when no
// such Accept waits. Held requests it settles are released.
func (w *Workspace) applyOwnerAcceptedContract(ctx context.Context) (bool, error) {
	if w.runtime == nil {
		return false, nil
	}
	applied, err := w.runtime.ApplyOwnerAcceptedProjectContract(ctx)
	if !applied {
		return false, err
	}
	w.permissions.mu.Lock()
	keys := make([]string, 0, len(w.permissions.build.ownerHeld))
	for key := range w.permissions.build.ownerHeld {
		keys = append(keys, key)
	}
	w.permissions.mu.Unlock()
	w.releaseOwnerHeld(keys...)
	w.clearArchitecturePlanningBlock()
	w.refreshGatesSoon()
	w.requestRepaint()
	return true, err
}

// The browser and the Board both apply the same owner acceptance. Clear
// planning notices for that gate once the accepted revision is active.
func (w *Workspace) clearArchitecturePlanningBlock() {
	w.chatBinding.mu.Lock()
	if line, _ := planningContextLine(w.chatBinding.paneError); line == architectureReviewNext {
		w.chatBinding.paneError = ""
	}
	w.chatBinding.mu.Unlock()

	w.draftReject.mu.Lock()
	if line, _ := planningContextLine(w.draftReject.mark.reason); line == architectureReviewNext {
		w.draftReject.mark = draftRejectMark{}
	}
	w.draftReject.mu.Unlock()

	m := w.marshalSession()
	m.mu.Lock()
	if p := w.marshalPanel(); p != nil && p.State == marshal.Drafting && len(p.run.Tasks) == 0 {
		if line, _ := planningContextLine(p.Note); line == architectureReviewNext {
			w.setMarshalPanel(nil)
		}
	}
	m.mu.Unlock()
}

// releaseOwnerHeld forgets held project-contract requests: they no longer
// wait for the owner.
func (w *Workspace) releaseOwnerHeld(keys ...string) {
	w.permissions.mu.Lock()
	defer w.permissions.mu.Unlock()
	for _, key := range keys {
		delete(w.permissions.outstanding, key)
		delete(w.permissions.build.ownerHeld, key)
	}
}

// architectureMemoryChanged reports an Accept that did not apply because a
// memory record the owner confirmed or retired since the revision was drafted
// changes its rules; the updated revision waits for the owner's review.
func architectureMemoryChanged(err error) bool {
	return errors.Is(err, store.ErrArchitectureMemoryChanged)
}

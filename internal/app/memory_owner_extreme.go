//go:build !governed

package app

import (
	"context"
	"errors"

	"github.com/Zen1th53/marshal/internal/model"
	"github.com/Zen1th53/marshal/internal/permission"
	"github.com/Zen1th53/marshal/internal/projectcontext"
)

// mandatoryMemoryRefs maps memory ID -> contract class for refs in the
// accepted contract's Required list. No accepted contract (or one awaiting
// review) is an empty map.
func (r *Runtime) mandatoryMemoryRefs(ctx context.Context) (map[string]string, error) {
	out := map[string]string{}
	if r == nil || r.store == nil {
		return out, nil
	}
	accepted, err := r.store.ReadAcceptedProjectContract(ctx, r.ProjectContractBinding())
	if errors.Is(err, projectcontext.ErrReviewPending) || errors.Is(err, projectcontext.ErrMissing) {
		return out, nil
	}
	if err != nil {
		return nil, err
	}
	for _, ref := range accepted.Contract.Required {
		out[ref.ID] = ref.Class
	}
	return out, nil
}

// contractInventoryAffected reports whether an accepted project contract
// exists, so a change of eligible memory makes it out of date.
func (r *Runtime) contractInventoryAffected(ctx context.Context) bool {
	if r == nil || r.store == nil {
		return false
	}
	_, err := r.store.ReadAcceptedProjectContract(ctx, r.ProjectContractBinding())
	return err == nil
}

// contractMemoryStale reports whether the accepted project contract no longer
// names the memory inventory as it is now: a confirm, edit or tombstone of
// owner memory happened after the owner accepted it.
func (r *Runtime) contractMemoryStale(ctx context.Context) bool {
	if r == nil || r.store == nil {
		return false
	}
	binding := r.ProjectContractBinding()
	accepted, err := r.store.ReadAcceptedProjectContract(ctx, binding)
	if err != nil || accepted.Contract.ReviewedInventoryDigest == "" {
		return false
	}
	principal, err := requiredArchitectureOwner(ctx, r)
	if err != nil {
		return false
	}
	audience, err := r.projectContractOwnerAudience(ctx, principal.ID)
	if err != nil {
		return false
	}
	_, digest, err := r.store.ProjectContractInventory(ctx, binding, audience)
	return err == nil && digest != accepted.Contract.ReviewedInventoryDigest
}

// ownerMemoryApprovalRequest binds a live MCP candidate to its admitted
// proposal so the broker commits the same decision the queue would.
func (r *Runtime) ownerMemoryApprovalRequest(ctx context.Context, rec model.MemoryRecordV2) permission.Request {
	req := MemoryPermissionRequest(rec)
	c, err := r.store.MCPMemoryByRecordID(ctx, r.ProjectID(), rec.ID)
	if err != nil {
		return req
	}
	p, err := r.store.MCPProposal(ctx, r.ProjectID(), c.Occurrence)
	if err != nil {
		return req
	}
	req.ProposalID, req.SourceOccurrence, req.SourceLaunch, req.Who = c.Occurrence, c.Occurrence, p.Launch, "Marshal"
	return req
}

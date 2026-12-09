//go:build !governed

package store

import (
	"context"
	"database/sql"
	"errors"

	"github.com/Zen1th53/marshal/internal/model"
	"github.com/Zen1th53/marshal/internal/projectcontext"
)

// ErrArchitectureMemoryChanged refuses to apply an owner's Accept because a
// memory record the owner confirmed or retired after the revision was drafted
// changes the revision's binding rules. A fresh revision built on the current
// memory is offered for review in its place.
var ErrArchitectureMemoryChanged = errors.New("ARCHITECTURE_MEMORY_CHANGED")

// rebaseMemoryReason is the reason a re-based reference carries.
const rebaseMemoryReason = "Confirmed by the owner after this revision was drafted; carried as project context."

// rebaseMemoryOccurrence names the re-base as the reference's acceptance.
const rebaseMemoryOccurrence = "owner-memory-rebase"

// rebaseProjectContractTx re-bases contract c onto the project's current
// confirmed memory: records confirmed since the draft are added as project
// context, context references to records no longer confirmed are dropped,
// and references whose record only changed state follow the record. changed
// is false when c already matches the current memory. alters is true when the
// change touches a binding rule: a mandatory reference whose record was
// retired or whose content changed. Then the owner must review the result.
func rebaseProjectContractTx(ctx context.Context, tx *sql.Tx, c projectcontext.Contract, audience ProjectContextAudience) (rebased projectcontext.Contract, changed, alters bool, err error) {
	inventory, err := readProjectContractInventory(ctx, tx, c.Project, audience)
	if err != nil {
		return c, false, false, err
	}
	current := map[string]model.MemoryRecordV2{}
	for _, r := range inventory {
		current[r.ID] = r
	}
	rebased = c
	rebased.Required = nil
	rebased.ReviewedInventoryDigest = projectInventoryDigest(inventory)
	known := map[string]bool{}
	for _, ref := range c.Required {
		known[ref.ID] = true
		r, ok := current[ref.ID]
		if !ok {
			// Retired, superseded or no longer confirmed.
			if ref.Mandatory() {
				alters = true
			}
			continue
		}
		if ref.Mandatory() && r.ContentDigest != ref.ContentDigest {
			alters = true
		}
		ref.Scope, ref.ScopeID, ref.Revision = string(r.Scope), r.ScopeID, r.Revision
		ref.ContentDigest, ref.StateFingerprint = r.ContentDigest, projectcontext.MemoryFingerprint(r)
		rebased.Required = append(rebased.Required, ref)
	}
	for _, r := range inventory {
		if known[r.ID] {
			continue
		}
		rebased.Required = append(rebased.Required, projectcontext.MemoryRef{Scope: string(r.Scope), ScopeID: r.ScopeID, ID: r.ID, ProjectID: r.ProjectID, Revision: r.Revision,
			ContentDigest: r.ContentDigest, StateFingerprint: projectcontext.MemoryFingerprint(r), Class: projectcontext.ContextOnly,
			Applies: projectcontext.Applicability{ProjectWide: true}, AcceptanceOccurrence: rebaseMemoryOccurrence, Reason: rebaseMemoryReason})
	}
	if rebased.Required == nil {
		rebased.Required = []projectcontext.MemoryRef{}
	}
	if rebased, err = rebased.Canonical(); err != nil {
		return c, false, false, err
	}
	before, err := c.CanonicalDigest()
	if err != nil {
		return c, false, false, err
	}
	after, err := rebased.CanonicalDigest()
	if err != nil {
		return c, false, false, err
	}
	return rebased, before != after, alters, nil
}

// ownerAcceptedDigestTx is the digest the owner accepted for the active
// revision when Marshal re-based it onto newer confirmed memory before it
// became active; empty when the owner accepted exactly what is active.
func ownerAcceptedDigestTx(ctx context.Context, tx *sql.Tx, project projectcontext.ProjectBinding, id string, revision int64, active string) string {
	var digest string
	err := tx.QueryRowContext(ctx, `SELECT contract_digest FROM extreme_project_contract_instruction_receipts WHERE project_id=? AND contract_id=? AND revision=? AND contract_digest<>? ORDER BY rowid DESC LIMIT 1`, project.StorageID, id, revision, active).Scan(&digest)
	if err != nil {
		return ""
	}
	return digest
}

// Covers reports whether digest names the active revision: its own digest, or
// the digest the owner accepted before Marshal re-based it onto newer
// confirmed memory.
func (a AcceptedProjectContract) Covers(digest string) bool {
	return digest != "" && (digest == a.Digest || digest == a.OwnerAcceptedDigest)
}

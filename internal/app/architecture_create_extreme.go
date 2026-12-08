//go:build !governed

package app

import (
	"context"
	"errors"

	"github.com/Zen1th53/marshal/internal/archconform"
	"github.com/Zen1th53/marshal/internal/model"
	"github.com/Zen1th53/marshal/internal/projectcontext"
	"github.com/Zen1th53/marshal/internal/store"
)

// StructureLaunch names the launch, owner and provider of a structure-only
// draft registered with no Marshal chat open.
const StructureLaunch = "structure"

// structureSubmission prefixes the submission ID of a structure-only draft.
const structureSubmission = "structure-"

// structureMemoryReason is why a structure-only draft makes no memory
// binding: no model read the entries, so each one stays context only.
const structureMemoryReason = archconform.NotDescribed + ": Marshal drafted the structure from the code and classified no memory entry"

// ProjectStructureDraft drafts the architecture of the project from its
// working tree with no model: the parts are directories, the dependencies
// are the uses the code has, and no part is described. Every memory entry
// the owner's inventory lists is kept as context only, so the draft makes
// nothing binding. It reads files and the store; it changes neither.
func (r *Runtime) ProjectStructureDraft(ctx context.Context, owner string) (StructureDraft, error) {
	out, _, err := r.projectStructureDraft(ctx, owner, "")
	return out, err
}

func (r *Runtime) projectStructureDraft(ctx context.Context, owner, commit string) (StructureDraft, archconform.StructureDraft, error) {
	if r == nil || r.store == nil {
		return StructureDraft{}, archconform.StructureDraft{}, model.ErrUnavailable
	}
	if owner == "" {
		owner = StructureLaunch
	}
	binding := r.ProjectContractBinding()
	audience, err := r.projectContractOwnerAudience(ctx, owner)
	if err != nil {
		return StructureDraft{}, archconform.StructureDraft{}, err
	}
	inventory, digest, err := r.store.ProjectContractInventory(ctx, binding, audience)
	if err != nil {
		return StructureDraft{}, archconform.StructureDraft{}, err
	}
	base := structureBase(binding)
	base.ReviewedInventoryDigest = digest
	for _, m := range inventory {
		base.Required = append(base.Required, projectcontext.MemoryRef{Scope: string(m.Scope), ScopeID: m.ScopeID, ID: m.ID, ProjectID: m.ProjectID, Revision: m.Revision,
			ContentDigest: m.ContentDigest, StateFingerprint: projectcontext.MemoryFingerprint(m), Class: projectcontext.ContextOnly,
			Applies: projectcontext.Applicability{ProjectWide: true}, AcceptanceOccurrence: StructureLaunch, Reason: structureMemoryReason})
	}
	return structureDraftOf(ctx, r.ProjectRoot(), commit, base)
}

// admitStructureDraft journals the structure-only draft as a submission of
// launch l when no architecture is accepted and none of the launch waits.
// fresh is false when nothing was journaled.
func (r *Runtime) admitStructureDraft(ctx context.Context, l MCPLaunch, commit string) (StructureDraft, store.MCPProposal, bool, error) {
	binding := r.ProjectContractBinding()
	if _, err := r.store.ReadAcceptedProjectContract(ctx, binding); err == nil {
		return StructureDraft{}, store.MCPProposal{}, false, nil
	} else if !errors.Is(err, projectcontext.ErrReviewPending) {
		return StructureDraft{}, store.MCPProposal{}, false, err
	}
	if _, found, err := r.store.ReadPendingProjectContract(ctx, binding, l.ID); err != nil || found {
		return StructureDraft{}, store.MCPProposal{}, false, err
	}
	out, draft, err := r.projectStructureDraft(ctx, l.Owner, commit)
	if err != nil {
		return out, store.MCPProposal{}, false, err
	}
	if err := ValidateContractDrawable(out.Contract); err != nil {
		return out, store.MCPProposal{}, false, err
	}
	if err := r.ValidateCompiledProjectContract(ctx, out.Contract, &draft.Compilation); err != nil {
		return out, store.MCPProposal{}, false, err
	}
	submission := r.runtimeSubmission(ctx, l.ID, structureSubmission+out.Digest[:32])
	p, fresh, err := r.store.AdmitMCPProjectContract(ctx, store.MCPProposal{ID: occurrenceMCP(l.ID, submission), Launch: l.ID, Owner: l.Owner, Provider: l.Provider, Submission: submission},
		store.ProjectContractSubmission{Action: "project-contract", Contract: out.Contract, IntegrationCommit: commit})
	if err != nil {
		return out, p, false, err
	}
	out.Registered = true
	return out, p, fresh, nil
}

// RegisterProjectStructureDraft makes the structure-only draft the pending
// architecture when none is accepted and none waits, with no Marshal chat:
// the owner sees it when the architecture is opened. Registered is false
// when an architecture is already accepted or waiting.
func (r *Runtime) RegisterProjectStructureDraft(ctx context.Context) (StructureDraft, error) {
	if r == nil || r.store == nil {
		return StructureDraft{}, model.ErrUnavailable
	}
	if err := r.store.InitMCPProposals(ctx); err != nil {
		return StructureDraft{}, err
	}
	if _, found, err := r.store.ReadPendingProjectContract(ctx, r.ProjectContractBinding(), ""); err != nil || found {
		return StructureDraft{}, err
	}
	out, _, _, err := r.admitStructureDraft(ctx, MCPLaunch{ID: StructureLaunch, Owner: StructureLaunch, Provider: StructureLaunch}, "")
	return out, err
}

// RegisterStructureDraft makes the structure-only draft the pending
// architecture of launch l, exactly as a submission of that launch would
// be: the Board shows it as the owner's decision and the owner's Accept
// binds to it. It runs no model. registered is false when an architecture
// is accepted or one of the launch already waits. The caller holds the
// launch's lease.
func (w *MCPService) RegisterStructureDraft(ctx context.Context, l MCPLaunch) (StructureDraft, bool, error) {
	if w == nil || w.runtime == nil || w.store == nil || l.ID == "" || l.Owner == "" || l.Provider == "" {
		return StructureDraft{}, false, model.ErrUnavailable
	}
	out, p, fresh, err := w.runtime.admitStructureDraft(ctx, l, "")
	if err != nil || !out.Registered {
		return out, false, err
	}
	if _, err := w.ResumeProjectContract(ctx, l, p); err != nil {
		return out, false, err
	}
	return out, fresh, nil
}

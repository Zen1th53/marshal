//go:build !governed

package app

import (
	"context"
	"errors"
	"fmt"

	"github.com/Zen1th53/marshal/internal/archconform"
	"github.com/Zen1th53/marshal/internal/marshal"
	"github.com/Zen1th53/marshal/internal/model"
	"github.com/Zen1th53/marshal/internal/projectcontext"
	"github.com/Zen1th53/marshal/internal/projectid"
	"github.com/Zen1th53/marshal/internal/store"
)

// SyncLaunch names the launch, owner and provider of a generated revision
// registered with no Marshal chat open.
const SyncLaunch = "sync"

// syncSubmission prefixes the submission ID of a generated revision.
const syncSubmission = "sync-"

// RuntimeProposalLaunch reports whether launch is one the runtime uses for
// a revision it drafts itself from the code. Such a submission belongs to no
// Marshal chat, so a chat restart never withdraws it.
func RuntimeProposalLaunch(launch string) bool {
	return launch == SyncLaunch || launch == StructureLaunch
}

// runtimeSubmission is the submission ID for a runtime-drafted revision with
// the given base. A submission is keyed by its content, so a draft that was
// withdrawn (expired) without the owner's decision could never be offered
// again for the same code. Such a draft takes the next free attempt suffix;
// an admitted, accepted or decided one keeps its ID, so a repeat stays
// idempotent.
func (r *Runtime) runtimeSubmission(ctx context.Context, launch, base string) string {
	if !RuntimeProposalLaunch(launch) {
		return base
	}
	submission := base
	for attempt := 2; attempt <= 16; attempt++ {
		old, err := r.store.MCPProposal(ctx, r.ProjectContractBinding().StorageID, occurrenceMCP(launch, submission))
		if err != nil || old.State != "expired" {
			return submission
		}
		submission = fmt.Sprintf("%s-%d", base, attempt)
	}
	return submission
}

// syncMemoryReason is why a generated revision makes no new memory binding.
const syncMemoryReason = "Marshal wrote this revision from the code and classified no new memory entry"

// ErrNoAcceptedArchitecture is returned when there is nothing to revise.
var ErrNoAcceptedArchitecture = errors.New("no architecture is accepted yet: `marshal architecture create` drafts the first one from the code")

// ProjectGeneratedRevision writes the next revision of the accepted
// architecture from the working tree with no model. It keeps the accepted
// grouping, names and text, writes the dependencies and counts the code
// has, and leaves a use the accepted architecture does not allow to the
// owner: allow names the ones the owner allows in this revision. Every
// memory entry keeps the class the owner accepted; an entry added since is
// kept as context only. It reads files and the store; it changes neither.
func (r *Runtime) ProjectGeneratedRevision(ctx context.Context, owner string, allow []archconform.Pair) (GeneratedRevision, error) {
	out, _, err := r.projectGeneratedRevision(ctx, owner, r.ArchitectureRevisionCommit(ctx), allow)
	return out, err
}

func (r *Runtime) projectGeneratedRevision(ctx context.Context, owner, commit string, allow []archconform.Pair) (GeneratedRevision, archconform.Sync, error) {
	if r == nil || r.store == nil {
		return GeneratedRevision{}, archconform.Sync{}, model.ErrUnavailable
	}
	if owner == "" {
		owner = SyncLaunch
	}
	binding := r.ProjectContractBinding()
	accepted, err := r.store.ReadAcceptedProjectContract(ctx, binding)
	if errors.Is(err, projectcontext.ErrReviewPending) {
		return GeneratedRevision{}, archconform.Sync{}, ErrNoAcceptedArchitecture
	}
	if err != nil {
		return GeneratedRevision{}, archconform.Sync{}, err
	}
	audience, err := r.projectContractOwnerAudience(ctx, owner)
	if err != nil {
		return GeneratedRevision{}, archconform.Sync{}, err
	}
	inventory, digest, err := r.store.ProjectContractInventory(ctx, binding, audience)
	if err != nil {
		return GeneratedRevision{}, archconform.Sync{}, err
	}
	base := accepted.Contract
	// The revision follows the stored version, whatever the contract says.
	base.Revision = accepted.Version
	classified := map[string]projectcontext.MemoryRef{}
	for _, ref := range base.Required {
		classified[ref.ID] = ref
	}
	base.Required, base.ReviewedInventoryDigest = nil, digest
	added := 0
	for _, m := range inventory {
		ref, known := classified[m.ID]
		if !known {
			added++
			ref = projectcontext.MemoryRef{Class: projectcontext.ContextOnly, Applies: projectcontext.Applicability{ProjectWide: true}, AcceptanceOccurrence: SyncLaunch, Reason: syncMemoryReason}
		}
		ref.Scope, ref.ScopeID, ref.ID, ref.ProjectID, ref.Revision = string(m.Scope), m.ScopeID, m.ID, m.ProjectID, m.Revision
		ref.ContentDigest, ref.StateFingerprint = m.ContentDigest, projectcontext.MemoryFingerprint(m)
		base.Required = append(base.Required, ref)
	}
	out, sync, err := generatedRevisionOf(ctx, r.ProjectRoot(), commit, base, allow)
	if err != nil {
		return out, sync, err
	}
	// The stored digest is what the next revision supersedes.
	out.Contract.SupersedesDigest = accepted.Digest
	if out.Digest, err = out.Contract.CanonicalDigest(); err != nil {
		return out, sync, err
	}
	out.NewMemory = added
	return out, sync, nil
}

// RegisterProjectGeneratedRevision makes the generated revision the
// pending architecture, with no Marshal chat: the owner sees it when the
// architecture is opened and accepts it there as any other revision.
// Registered is false when nothing changed, when a new use still waits for
// the owner's decision, or when another architecture already waits.
func (r *Runtime) RegisterProjectGeneratedRevision(ctx context.Context, allow []archconform.Pair) (GeneratedRevision, error) {
	if r == nil || r.store == nil {
		return GeneratedRevision{}, model.ErrUnavailable
	}
	if err := r.store.InitMCPProposals(ctx); err != nil {
		return GeneratedRevision{}, err
	}
	out, _, _, err := r.admitGeneratedRevision(ctx, MCPLaunch{ID: SyncLaunch, Owner: SyncLaunch, Provider: SyncLaunch}, allow, nil)
	return out, err
}

// admitGeneratedRevision journals the generated revision as a submission
// of launch l. fresh is false when nothing was journaled.
func (r *Runtime) admitGeneratedRevision(ctx context.Context, l MCPLaunch, allow []archconform.Pair, delivery *architectureDeliveryWait) (GeneratedRevision, store.MCPProposal, bool, error) {
	binding := r.ProjectContractBinding()
	commit := r.ArchitectureRevisionCommit(ctx)
	if delivery != nil && commit != delivery.head {
		return GeneratedRevision{}, store.MCPProposal{}, false, projectcontext.Changed("architecture revision source")
	}
	out, sync, err := r.projectGeneratedRevision(ctx, l.Owner, commit, allow)
	if err == nil && delivery != nil && len(out.NewUses) > 0 {
		// Include new edges in the proposal. They become allowed only if
		// the owner accepts this exact revision.
		for _, use := range out.NewUses {
			allow = append(allow, use.Pair)
		}
		out, sync, err = r.projectGeneratedRevision(ctx, l.Owner, commit, allow)
	}
	if err != nil {
		return out, store.MCPProposal{}, false, err
	}
	if !out.Changed || len(out.NewUses) > 0 || len(out.Problems) > 0 ||
		delivery != nil && out.Contract.SupersedesDigest != delivery.previous {
		return out, store.MCPProposal{}, false, nil
	}
	if _, found, err := r.store.ReadPendingProjectContract(ctx, binding, ""); err != nil || found {
		return out, store.MCPProposal{}, false, err
	}
	if err := ValidateContractDrawable(out.Contract); err != nil {
		return out, store.MCPProposal{}, false, err
	}
	compilation := archconform.Compilation{Contract: out.Contract, Admission: sync.Admission, Report: sync.Report, Bytes: sync.Bytes}
	if err := r.ValidateCompiledProjectContract(ctx, out.Contract, &compilation); err != nil {
		return out, store.MCPProposal{}, false, err
	}
	accepted, err := r.store.ReadAcceptedProjectContract(ctx, binding)
	if err != nil {
		return out, store.MCPProposal{}, false, err
	}
	if accepted.Digest != out.Contract.SupersedesDigest || r.ArchitectureRevisionCommit(ctx) != commit {
		return out, store.MCPProposal{}, false, projectcontext.Changed("architecture revision source")
	}
	submission := r.runtimeSubmission(ctx, l.ID, syncSubmission+out.Digest[:32])
	p, fresh, err := r.store.AdmitMCPProjectContract(ctx, store.MCPProposal{ID: occurrenceMCP(l.ID, submission), Launch: l.ID, Owner: l.Owner, Provider: l.Provider, Submission: submission},
		store.ProjectContractSubmission{Action: "project-contract", ExpectedVersion: accepted.Version, Contract: out.Contract, IntegrationCommit: commit})
	if err != nil {
		return out, p, false, fmt.Errorf("register the generated revision: %w", err)
	}
	out.Registered = true
	return out, p, fresh, nil
}

// ArchitectureRevisionCommit is the exact integration source of an Auto run
// waiting for delivery. Ordinary architecture sync uses the working tree.
func (r *Runtime) ArchitectureRevisionCommit(ctx context.Context) string {
	if r == nil || r.store == nil {
		return ""
	}
	id, stored, err := r.store.LatestMarshalRun(ctx, r.ProjectID())
	run := stored.Value
	if err != nil || !deferArchitectureGate(run) || run.State != marshal.Verifying {
		return ""
	}
	p, err := r.store.GetActivePlan(ctx, projectid.ID(r.ProjectIdentity()))
	if err != nil || p.ID != run.PlanID || p.Version != run.PlanVersion || !p.DefersArchitecture() {
		return ""
	}
	s := MarshalService{Repository: r.ProjectRoot(), Worktrees: r.layout.Worktrees}
	head, exists, err := s.observeIntegrationHead(ctx, id, run)
	if err != nil || !exists {
		return ""
	}
	return head
}

// RegisterGeneratedRevision makes the generated revision the pending
// architecture of launch l, exactly as a submission of that launch would
// be, so the owner's Accept binds to it. It runs no model. The caller holds
// the launch's lease.
func (w *MCPService) RegisterGeneratedRevision(ctx context.Context, l MCPLaunch, allow []archconform.Pair) (GeneratedRevision, bool, error) {
	if w == nil || w.runtime == nil || w.store == nil || l.ID == "" || l.Owner == "" || l.Provider == "" {
		return GeneratedRevision{}, false, model.ErrUnavailable
	}
	out, p, fresh, err := w.runtime.admitGeneratedRevision(ctx, l, allow, nil)
	if err != nil || !out.Registered {
		return out, false, err
	}
	if _, err := w.ResumeProjectContract(ctx, l, p); err != nil {
		return out, false, err
	}
	return out, fresh, nil
}

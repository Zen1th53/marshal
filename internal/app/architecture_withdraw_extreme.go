//go:build !governed

package app

import (
	"context"
	"errors"
	"fmt"

	"github.com/Zen1th53/marshal/internal/projectcontext"
)

// closedRevisionReason is recorded on a revision withdrawn because the owner
// closed the run that waited for its Accept.
const closedRevisionReason = "owner closed the run without delivering"

// withdrawRevisionOnClose withdraws the architecture revision that waits for
// the owner's Accept, by the rule for any revision withdrawn without the
// owner's decision: its proposal expires, so nothing binds an Accept to it
// and the Board no longer asks for it. It stays in the proposal history. A
// revision the owner already accepted (being applied) is left alone. It
// returns the withdrawn revision, 0 when none waited.
func (s *MarshalService) withdrawRevisionOnClose(ctx context.Context) (int64, error) {
	if s == nil || s.runtime == nil || s.runtime.store == nil {
		return 0, nil
	}
	st := s.runtime.store
	binding := s.runtime.ProjectContractBinding()
	pending, found, err := st.ReadPendingProjectContract(ctx, binding, "")
	if err != nil || !found || pending.Occurrence == "" {
		return 0, err
	}
	p, err := st.MCPProposal(ctx, binding.StorageID, pending.Occurrence)
	if err != nil {
		return 0, err
	}
	if p.State != "admitted" && p.State != "answer_accepted" {
		return 0, nil
	}
	if err := st.SetMCPProposalState(ctx, binding.StorageID, pending.Occurrence, "expired", closedRevisionReason); err != nil {
		return 0, err
	}
	if err := st.ResolveMarshalProposal(ctx, binding.StorageID, pending.Occurrence, "expired"); err != nil {
		return 0, err
	}
	return pending.Revision, nil
}

// WithdrawnByCloseNote and WithdrawnNote are what a review page of a
// withdrawn revision says in place of its Accept.
const (
	WithdrawnByCloseNote = "Revision %d was withdrawn when its run was closed. The next goal drafts a new one."
	WithdrawnNote        = "Revision %d was withdrawn before it was accepted. Open the architecture again to see the current one."
)

// WithdrawnReviewNote reports, for a review built from the project contract
// id at revision with digest, why it can no longer be accepted: "" while
// that contract waits for the owner, is accepted (or superseded by a later
// accepted revision) or is being applied after the owner's Accept.
func (r *Runtime) WithdrawnReviewNote(ctx context.Context, id string, revision int64, digest string) (string, error) {
	if r == nil || r.store == nil || digest == "" {
		return "", nil
	}
	binding := r.ProjectContractBinding()
	pending, found, err := r.store.ReadPendingProjectContract(ctx, binding, "")
	if err != nil || found && pending.Digest == digest {
		return "", err
	}
	accepted, err := r.store.ReadAcceptedProjectContract(ctx, binding)
	switch {
	case errors.Is(err, projectcontext.ErrReviewPending):
	case err != nil:
		return "", err
	case accepted.Digest == digest, accepted.Contract.ID == id && accepted.Contract.Revision > revision:
		return "", nil
	}
	if _, applying, err := r.store.ReadOwnerAcceptedProjectContract(ctx, binding); err != nil || applying {
		return "", err
	}
	_, reason, _, err := r.store.ProjectContractProposalOutcome(ctx, binding, digest)
	if err != nil {
		return "", err
	}
	if reason == closedRevisionReason {
		return fmt.Sprintf(WithdrawnByCloseNote, revision), nil
	}
	return fmt.Sprintf(WithdrawnNote, revision), nil
}

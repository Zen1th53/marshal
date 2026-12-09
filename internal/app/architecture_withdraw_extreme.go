//go:build !governed

package app

import "context"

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

package work

import (
	"context"
	"errors"
	"slices"
)

// Accept merges a run's branch into the user's branch, with its history. An
// error says in one sentence why not, with the files of a conflict. Nothing was
// merged then, except when Delivery.Into is set: only the note about it failed. A run that was declined can still be accepted.
func (h *Head) Accept(ctx context.Context, run string) (Delivery, error) {
	d, _, err := h.accept(ctx, run, "", false, nil, nil, "")
	return d, err
}

// AcceptPast is Accept for a run with InTheWay: it first commits these files of the user or
// puts them aside, limited to the names shown with this click. The explanation is
// empty when nothing stood in the way. A failed restore keeps the backup branch.
// When the merge is refused after OwnCommit, the commit stays and the error
// says so. When other files are in the way than InTheWay names, nothing is done, and
// InTheWay names them then.
func (h *Head) AcceptPast(ctx context.Context, run string, own OwnWay, shown []string) (d Delivery, said string, err error) {
	if own != OwnCommit && own != OwnAside {
		return Delivery{}, "", errors.New("Marshal does not know what to do with your changes.")
	}
	return h.accept(ctx, run, own, false, slices.Clone(shown), nil, "")
}

// Decline leaves the user's branch as it is. The run's branch is kept and named, and is
// empty when the run never began. A result that this run went on from waits for the user
// again, but not when its merge was refused and this run was to repair that: then it is
// declined too, as are earlier tries that did not come to their end. Each can still be
// accepted.
func (h *Head) Decline(ctx context.Context, run string) (Delivery, error) {
	return h.decline(ctx, run, false, "")
}

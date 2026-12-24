package work

import (
	"context"

	"github.com/Zen1th53/marshal/internal/work/git"
	"github.com/Zen1th53/marshal/internal/work/identity"
)

// Identity is the name that Git puts on the user's commits.
type Identity struct {
	Name, Email string
	Why         string // one sentence when something is missing; empty when all is there
}

// Identity says whether Git knows the user. Without it work goes on, and commits
// that Marshal makes carry the name "Marshal".
func (h *Head) Identity(ctx context.Context) Identity {
	name, email := identity.Read(ctx, git.Run, h.needs.Folder)
	who := Identity{Name: name, Email: email}
	if name == "" || email == "" {
		who.Why = "Git does not know your name and email yet, so commits made here can carry the name “Marshal” instead of yours."
	}
	return who
}

// SaveIdentity keeps the user's name and email for this project's repository only.
func (h *Head) SaveIdentity(ctx context.Context, name, email string) error {
	if _, err := h.workers.Look(ctx, h.needs.Folder); err != nil {
		return err
	}
	return identity.Write(ctx, git.Run, h.needs.Folder, name, email)
}

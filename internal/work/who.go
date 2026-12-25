package work

import (
	"context"

	"github.com/Zen1th53/marshal/internal/work/git"
	"github.com/Zen1th53/marshal/internal/work/identity"
)

// Identity is the name that Git puts on the user's commits.
type Identity struct {
	Name, Email string // empty when Git does not know it
}

// Identity says whether Git knows the user. When it does not, work goes on, and commits
// that Marshal makes carry the name "Marshal".
func (h *Head) Identity(ctx context.Context) Identity {
	name, email := identity.Read(ctx, git.Run, h.needs.Folder)
	return Identity{Name: name, Email: email}
}

// SaveIdentity keeps the user's name and email for this project's repository only.
func (h *Head) SaveIdentity(ctx context.Context, name, email string) error {
	if _, err := h.workers.Look(ctx, h.needs.Folder); err != nil {
		return err
	}
	return identity.Write(ctx, git.Run, h.needs.Folder, name, email)
}

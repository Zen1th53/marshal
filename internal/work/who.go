package work

import (
	"context"
	"fmt"

	"github.com/Zen1th53/marshal/internal/work/deliver"
	"github.com/Zen1th53/marshal/internal/work/git"
	"github.com/Zen1th53/marshal/internal/work/identity"
)

// Identity is the name that Git puts on the user's commits.
type Identity struct {
	Name, Email string // empty when Git does not know it
}

// Identity is what the settings of Git say of the user. Git can know a name from elsewhere
// too, so this does not tell whether an order is refused for want of one.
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

// nameless is why something that needs a commit is not begun, or nil when Git knows whose
// commits they are. Marshal makes up no name. what was not done is a word such as "started".
func (h *Head) nameless(ctx context.Context, what string) error {
	return missingIdentity(ctx, identity.Git(h.workers.Git), h.needs.Folder, "Nothing was "+what)
}

// missingIdentity checks the folder where Git needs to make the commit.
func missingIdentity(ctx context.Context, run identity.Git, folder, what string) error {
	if !git.Nameless(ctx, folder, run) {
		return nil
	}
	missing, settings := "your name and your email address", "user.name and user.email"
	name, email := identity.Read(ctx, run, folder)
	switch {
	case name != "" && email == "":
		missing, settings = "your email address", "user.email"
	case name == "" && email != "":
		missing, settings = "your name", "user.name"
	}
	return fmt.Errorf("%s, because Git does not know %s, which every commit needs: set %s in the settings of Git, then try again.", what, missing, settings)
}

// namelessWork is nameless for an order that starts an engine. What else is wrong with the
// folder is said where the work begins.
func (h *Head) namelessWork(ctx context.Context) error {
	if _, err := h.workers.Look(ctx, h.needs.Folder); err != nil {
		return nil
	}
	return h.nameless(ctx, "started")
}

// namelessMerge is nameless for the merge of a run. Work that is in the user's branch
// already needs no commit.
func (h *Head) namelessMerge(ctx context.Context, k kept) error {
	err := h.nameless(ctx, "merged")
	if err == nil {
		return nil
	}
	if into, gone := deliver.Into(ctx, git.Run, k.Top, k.Into); gone == nil && deliver.Has(ctx, git.Run, k.Top, "refs/heads/"+k.Branch, "refs/heads/"+into) {
		return nil
	}
	return err
}

// settleError explains a lost identity without showing Git's diagnostic or the worker's path.
func settleError(ctx context.Context, folder string, err error) error {
	if why := missingIdentity(ctx, git.Run, folder, "The worker's changes remain in its folder without a commit"); why != nil {
		return why
	}
	return err
}

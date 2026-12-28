package work

import (
	"context"

	"github.com/Zen1th53/marshal/internal/work/git"
	"github.com/Zen1th53/marshal/internal/work/identity"
	"github.com/Zen1th53/marshal/internal/work/prepare"
)

// Functions is the list a window shows under Functions. Each stands alone: none
// waits for another one, only for what it works on.
func (h *Head) Functions(ctx context.Context) []Function {
	plan := Function{ID: "plan", Name: "Plan", Does: "Splits an order into short tasks and adds them to your task list.", Ready: true}
	build := Function{ID: "build", Name: "Build", Does: "Gives a task to a worker, who works beside you on its own branch.", Ready: true}
	review := Function{ID: "review", Name: "Review", Does: "Lets a fresh pair of eyes look at a worker's changes."}
	deliver := Function{ID: "deliver", Name: "Deliver", Does: "Shows a worker's changes and merges them into your branch."}
	if _, err := h.workers.Look(ctx, h.needs.Folder); err != nil {
		if offer := prepare.Look(ctx, prepare.Git(h.workers.Git), h.needs.Folder); offer != nil {
			build.Prepare = &Preparation{Button: offer.Button, Does: offer.Does, NeedsIdentity: git.Nameless(ctx, h.needs.Folder, h.workers.Git)}
		} else { // nothing is left to prepare when the first commit was made between the two questions
			_, err = h.workers.Look(ctx, h.needs.Folder)
		}
		if err != nil {
			build.Ready, build.Why = false, err.Error()
		}
	}
	why := "No worker has finished yet."
	open, asks := false, false
	runs, err := h.SavedRuns()
	if err != nil {
		why = err.Error()
	}
	for _, r := range runs {
		if r.State != Running && r.Branch != "" {
			review.Ready = true
			if r.State != RunAccepted {
				deliver.Ready = true
			}
		}
		open, asks = open || r.State == Running && !r.Asks, asks || r.Asks
	}
	if open {
		why = "The worker is still running."
	} else if asks {
		why = "A worker waits for you to press Start."
	}
	if !review.Ready {
		review.Why = why
	}
	if !deliver.Ready {
		deliver.Why = why
		if review.Ready {
			deliver.Why = "All finished work is already in your branch."
		}
	}
	return []Function{plan, build, review, deliver}
}

// Prepare is the click on Function.Prepare: it makes a Git repository in the
// project's folder where there is none, and a first commit of every file there.
// Where nothing is to be prepared any more it does nothing.
func (h *Head) Prepare(ctx context.Context) error {
	return h.prepare(ctx, nil)
}

// PrepareAs prepares the folder with the supplied identity for this repository only.
// Like Prepare, it leaves a repository that already has a commit alone.
func (h *Head) PrepareAs(ctx context.Context, name, email string) error {
	if err := identity.Validate(name, email); err != nil {
		return err
	}
	return h.prepare(ctx, func() error {
		return identity.Write(ctx, git.Run, h.needs.Folder, name, email)
	})
}

func (h *Head) prepare(ctx context.Context, saveIdentity func() error) error {
	h.folders.Lock()
	defer h.folders.Unlock()
	if _, err := h.workers.Look(ctx, h.needs.Folder); err == nil {
		return nil
	}
	if saveIdentity == nil && prepare.Look(ctx, git.Run, h.needs.Folder) != nil {
		if err := h.nameless(ctx, "prepared"); err != nil {
			return err
		}
	}
	defer h.changed()
	return prepare.Do(ctx, git.Run, h.needs.Folder, saveIdentity)
}

// CommitTree commits only the files agreed for a new tree or branch. Call it
// after the user's Git choice and before returning the head for dispatch.
func (h *Head) CommitTree(ctx context.Context, made, changed []string) error {
	h.folders.Lock()
	defer h.folders.Unlock()
	defer h.changed() // the first commit makes a folder ready for work, and no record says so
	return prepare.CommitTree(ctx, prepare.Git(h.workers.Git), h.needs.Folder, made, changed, func() error { return h.nameless(ctx, "committed") })
}

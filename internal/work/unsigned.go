package work

import (
	"cmp"
	"context"

	"github.com/Zen1th53/marshal/internal/work/deliver"
	"github.com/Zen1th53/marshal/internal/work/git"
	"github.com/Zen1th53/marshal/internal/work/messages"
)

// unsign takes the lines that name a tool out of the messages of a run's commits, on the
// worker's own branch. The commits of the user stay as they are: those of his branch, also
// when they came into this work, and those of a branch that he brought in.
func (h *Head) unsign(ctx context.Context, k kept) error {
	if k.Branch == "" || k.Brought {
		return nil
	}
	others := []string{k.Base, k.Met}
	if into, err := deliver.Into(ctx, deliver.Git(h.workers.Git), k.Top, k.Into); err == nil {
		others = append(others, "refs/heads/"+into)
	}
	seen := map[string]bool{k.ID: true}
	for from := k.From; from != "" && !seen[from]; {
		seen[from] = true
		old, err := h.load(from)
		if err != nil {
			break
		}
		if old.Brought {
			others = append(others, old.Commit, "refs/heads/"+old.Branch)
		}
		from = old.From
	}
	feed := func(text string) messages.Git { return git.Fed(text) }
	return messages.Rewrite(ctx, messages.Git(h.workers.Git), feed, k.Top, k.Branch, titleFor(k), others)
}

// unsignEnded is unsign for a run that is saved already.
func (h *Head) unsignEnded(ctx context.Context, k kept) error {
	if _, err := deliver.Tip(ctx, deliver.Git(h.workers.Git), k.Top, k.Branch); err != nil {
		return nil // whoever needs the branch says that it is gone
	}
	if err := h.unsign(ctx, k); err != nil {
		return err
	}
	tip, err := deliver.Tip(ctx, deliver.Git(h.workers.Git), k.Top, k.Branch)
	if err != nil || k.Brought || k.Commit == "" || k.Commit == tip {
		return err
	}
	return h.change(k.ID, func(k *kept) { k.Commit = tip })
}

// titleFor is the title of a run for a commit.
func titleFor(k kept) string { return cmp.Or(messages.Clean(k.Task.Title), "Work") }

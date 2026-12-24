package work

import (
	"context"
	"errors"
	"fmt"

	"github.com/Zen1th53/marshal/internal/work/deliver"
	"github.com/Zen1th53/marshal/internal/work/git"
)

// Diff returns what a run that has ended changed.
func (h *Head) Diff(ctx context.Context, run string) (Diff, error) {
	k, err := h.ended(run)
	if err != nil {
		return Diff{}, err
	}
	tip, err := deliver.Tip(ctx, git.Run, k.Top, k.Branch)
	if err != nil {
		return Diff{}, err
	}
	files, err := deliver.Diff(ctx, git.Run, k.Top, k.Base, tip)
	if err != nil {
		return Diff{}, err
	}
	d := Diff{Files: []Changed{}}
	for _, f := range files {
		c := Changed{Path: f.Path, Was: f.Was, Change: f.Change, Added: f.Added, Removed: f.Removed, Binary: f.Binary}
		for _, l := range f.Lines {
			c.Lines = append(c.Lines, Line(l))
		}
		d.Files = append(d.Files, c)
		d.Added += f.Added
		d.Removed += f.Removed
	}
	return d, nil
}

// Accept merges a run's branch into the user's branch, with its history. An
// error says in one sentence why not, with the files of a conflict. Nothing was
// merged then, except when Delivery.Into is set: only the note about it failed. A run that was declined can still be accepted.
func (h *Head) Accept(ctx context.Context, run string) (Delivery, error) {
	k, err := h.ended(run)
	if err != nil {
		return Delivery{}, err
	}
	ctx = context.WithoutCancel(ctx) // a merge is not left half way
	h.folders.Lock()
	defer h.folders.Unlock()
	into, err := deliver.Merge(ctx, git.Run, k.Top, k.Branch, k.Into, k.Task.Title)
	if err != nil {
		return Delivery{}, err
	}
	h.workers.Clear(ctx, k.Top, k.Path)
	err = h.change(run, func(k *kept) { k.State, k.Into = RunAccepted, into })
	if err != nil {
		err = fmt.Errorf("The work is in your branch %s now, but the list of runs could not be saved and does not show it.", into)
	}
	return Delivery{Branch: k.Branch, Into: into}, err
}

// Decline leaves the user's branch as it is. The run's branch is kept and named.
func (h *Head) Decline(ctx context.Context, run string) (Delivery, error) {
	k, err := h.ended(run)
	if err != nil {
		return Delivery{}, err
	}
	if k.State == RunAccepted {
		return Delivery{}, errors.New("This work is already in your branch " + k.Into + ".")
	}
	h.folders.Lock()
	defer h.folders.Unlock()
	h.workers.Clear(context.WithoutCancel(ctx), k.Top, k.Path)
	err = h.change(run, func(k *kept) { k.State = RunDeclined })
	if err != nil {
		err = fmt.Errorf("The work is kept on the branch %s, but the list of runs could not be saved and does not show it.", k.Branch)
	}
	return Delivery{Branch: k.Branch}, err
}

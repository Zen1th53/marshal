package work

import (
	"cmp"
	"context"
	"errors"
	"slices"
	"time"

	"github.com/Zen1th53/marshal/internal/work/bring"
	"github.com/Zen1th53/marshal/internal/work/git"
)

// Branch is one that no worker here has made and that has work of its own.
type Branch struct {
	Name  string
	Title string // of its last commit
	At    time.Time
	Ahead int // how many commits it has that the user's branch has not
}

// Branches are the branches that can be brought in, the newest first.
func (h *Head) Branches(ctx context.Context) ([]Branch, error) {
	place, err := h.workers.Look(ctx, h.needs.Folder)
	if err != nil {
		return nil, err
	}
	runs, err := h.Runs()
	if err != nil {
		return nil, err
	}
	list, err := bring.List(ctx, git.Run, place.Top, place.Branch, func(name string) bool {
		return slices.ContainsFunc(runs, func(r Run) bool { return r.Branch == name })
	})
	all := []Branch{}
	for _, b := range list {
		all = append(all, Branch(b))
	}
	return all, err
}

// Bring puts a branch into the list of runs as finished work. From then on it can
// be looked at, reviewed, tested, sent back and merged like that of a worker. The
// branch itself is never changed or taken away.
func (h *Head) Bring(ctx context.Context, branch string) (Run, error) {
	list, err := h.Branches(ctx)
	if err != nil {
		return Run{}, err
	}
	at := slices.IndexFunc(list, func(b Branch) bool { return b.Name == branch })
	if at < 0 {
		return Run{}, errors.New("This branch is not there any more, or it is in the list already.")
	}
	place, err := h.workers.Look(ctx, h.needs.Folder)
	if err != nil {
		return Run{}, err
	}
	base, err := bring.From(ctx, git.Run, place.Top, branch)
	if err != nil {
		return Run{}, err
	}
	now := time.Now()
	k := kept{
		Run: Run{ID: newID(), Task: Task{Title: cmp.Or(list[at].Title, branch)}, State: RunFinished, Started: now, Ended: now,
			Branch: branch, Into: place.Branch, Brought: true},
		Top: place.Top, Sub: place.Sub, Base: base,
	}
	h.measure(ctx, &k)
	return k.Run, h.save(k)
}

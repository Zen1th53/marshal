package work

import (
	"cmp"
	"context"
	"errors"
	"slices"
	"time"

	"github.com/Zen1th53/marshal/internal/work/bring"
	"github.com/Zen1th53/marshal/internal/work/deliver"
	"github.com/Zen1th53/marshal/internal/work/git"
	"github.com/Zen1th53/marshal/internal/work/older"
)

// Branch is one that no worker here has made and that has work of its own.
type Branch struct {
	Name  string
	Title string // of its last commit
	At    time.Time
	Ahead int // how many commits it has that the user's branch has not
}

// Branches are the branches that can be brought in, the newest first. Those of an older
// Marshal that is still open are left out; see OlderOpen, and BranchesHeld for the words.
func (h *Head) Branches(ctx context.Context) ([]Branch, error) {
	place, err := h.workers.Look(ctx, h.needs.Folder)
	if err != nil {
		return nil, err
	}
	runs, err := h.SavedRuns()
	if err != nil {
		return nil, err
	}
	list, err := bring.List(ctx, git.Run, place.Top, place.Branch, func(name string) bool {
		return h.leftToOlder(name) || slices.ContainsFunc(runs, func(r Run) bool { return r.Branch == name })
	})
	all := []Branch{}
	for _, b := range list {
		all = append(all, Branch(b))
	}
	return all, err
}

// BranchesHeld says in one or two sentences which work of an older Marshal Branches leaves
// out now, and why. It is empty when there is none. Show it beside the list, also when the
// list is empty: then it is the reason.
func (h *Head) BranchesHeld(ctx context.Context) (string, error) {
	if !h.olderOpen.Load() {
		return "", nil
	}
	place, err := h.workers.Look(ctx, h.needs.Folder)
	if err != nil {
		return "", err
	}
	runs, err := h.SavedRuns()
	if err != nil {
		return "", err
	}
	list, err := bring.List(ctx, git.Run, place.Top, place.Branch, func(name string) bool {
		return older.Run(name) == "" || slices.ContainsFunc(runs, func(r Run) bool { return r.Branch == name })
	})
	if err != nil || len(list) == 0 {
		return "", err
	}
	var names, titles []string
	for _, b := range list {
		names = append(names, b.Name)
	}
	whole := older.Look(ctx, git.Run, place.Top, names).Whole(names)
	for _, b := range list {
		if slices.Contains(whole, b.Name) {
			titles = append(titles, "“"+oneLine(cmp.Or(b.Title, "Work without a title"), 80)+"”")
		}
	}
	return "Work of the older Marshal waits: " + someOf(titles) + ". It cannot be taken in now, because that Marshal still has this folder open and can go on with it. Close that one, then look again.", nil
}

// BranchChanges shows what one of Branches has changed since it went off from the user's
// branch, without taking it in. It changes nothing.
func (h *Head) BranchChanges(ctx context.Context, branch string) (Diff, error) {
	place, err := h.workers.Look(ctx, h.needs.Folder)
	if err != nil {
		return Diff{}, err
	}
	tip, err := deliver.Tip(ctx, git.Run, place.Top, branch)
	if err != nil {
		return Diff{}, errors.New("This branch is not there any more.")
	}
	base, err := bring.From(ctx, git.Run, place.Top, branch)
	if err != nil {
		return Diff{}, err
	}
	files, err := deliver.Diff(ctx, git.Run, place.Top, base, tip)
	if err != nil {
		return Diff{}, err
	}
	return toDiff(files), nil
}

// Bring puts a branch into the list of runs as finished work. From then on it can
// be looked at, reviewed, tested, sent back and merged like that of a worker. The
// branch itself is never changed or taken away.
func (h *Head) Bring(ctx context.Context, branch string) (Run, error) {
	unlock, lockErr := h.lockWork()
	if lockErr != nil {
		return Run{}, lockErr
	}
	defer unlock()
	if h.leftToOlder(branch) {
		return Run{}, errors.New("The older Marshal still has this folder open and can go on with this work, so it is left alone here until that one is closed.")
	}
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
			Branch: branch, Into: place.Branch, Brought: true, Base: base},
		Top: place.Top, Sub: place.Sub,
	}
	h.measure(ctx, &k)
	return k.Run, h.save(k)
}

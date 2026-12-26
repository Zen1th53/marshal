package work

import (
	"context"
	"errors"
	"fmt"
	"slices"

	"github.com/Zen1th53/marshal/internal/work/deliver"
	"github.com/Zen1th53/marshal/internal/work/git"
	"github.com/Zen1th53/marshal/internal/work/rework"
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
	return toDiff(files), nil
}

func toDiff(files []deliver.File) Diff {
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
	return d
}

// Accept merges a run's branch into the user's branch, with its history. An
// error says in one sentence why not, with the files of a conflict. Nothing was
// merged then, except when Delivery.Into is set: only the note about it failed. A run that was declined can still be accepted.
func (h *Head) Accept(ctx context.Context, run string) (Delivery, error) {
	d, _, err := h.accept(ctx, run, "", false, nil, nil)
	return d, err
}

// OwnWay is what happens to changes of the user that stand in the way of a merge.
type OwnWay string

const (
	OwnCommit OwnWay = "commit" // they become a commit of the user's branch
	// OwnAside puts them on a branch of their own and takes them out of the folder. That
	// branch is among Branches. After Bring it is accepted like the work of a worker, and as
	// both changed the same files, that can be a conflict, which a worker can solve.
	OwnAside OwnWay = "aside"
)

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
	return h.accept(ctx, run, own, false, slices.Clone(shown), nil)
}

func (h *Head) accept(ctx context.Context, run string, own OwnWay, chat bool, shown []string, approved *approval) (_ Delivery, said string, err error) {
	title := ""
	defer func() {
		if err != nil {
			h.happened(about{what: "merge", run: run, title: title, chat: chat}, "failed: "+err.Error())
		}
	}()
	held, _, err := h.tree()
	if err != nil {
		return Delivery{}, "", err
	}
	if held {
		unlock, err := h.projectLock()
		if err != nil {
			return Delivery{}, "", err
		}
		defer unlock()
	}
	h.folders.Lock()
	defer h.folders.Unlock()
	k, err := h.ended(run)
	if err != nil {
		return Delivery{}, "", err
	}
	title = k.Task.Title
	ctx = context.WithoutCancel(ctx) // a merge is not left half way
	if k.State == RunAccepted {
		return Delivery{Branch: k.Branch, Into: k.Into}, "", nil
	}
	if approved != nil {
		all, err := h.everyRun()
		if err != nil {
			return Delivery{}, "", err
		}
		at := slices.IndexFunc(all, func(saved kept) bool { return saved.ID == run })
		if at < 0 {
			return Delivery{}, "", errors.New("The run could not be verified.")
		}
		k = all[at]
		if err := approved.check(k); err != nil {
			return Delivery{}, "", err
		}
	}

	if held {
		if k.Owner == "" {
			if k.Scope, err = h.resolve(ctx, k.Task); err != nil {
				return Delivery{}, "", err
			}
		}
		owner, err := h.reservation(k)
		if err != nil {
			return Delivery{}, "", err
		}
		if owner == "" {
			return Delivery{}, "", errors.New("Another worker has this branch. Merge or put aside its work first.")
		}
	} else {
		k.Scope = TreeHead{}
	}
	if approved != nil {
		if tip, err := deliver.Tip(ctx, git.Run, k.Top, k.Branch); err != nil || tip != approved.tip {
			return Delivery{}, "", deliver.SourceChanged
		}
	}
	if err := h.namelessMerge(ctx, k); err != nil {
		return Delivery{}, "", err
	}
	if err := h.unsignEnded(ctx, k); err != nil {
		return Delivery{}, "", fmt.Errorf("Nothing was merged. %w", err)
	}
	source, err := deliver.Tip(ctx, git.Run, k.Top, k.Branch)
	if err != nil {
		return Delivery{}, "", err
	}
	if approved != nil && source != approved.tip {
		return Delivery{}, "", deliver.SourceChanged
	}
	if err := h.mergeable(ctx, k, source); err != nil {
		return Delivery{}, "", err
	}
	dest, err := deliver.Into(ctx, git.Run, k.Top, k.Into)
	if err != nil {
		return Delivery{}, "", err
	}
	merge := func() (string, error) {
		return deliver.Merge(ctx, git.Run, k.Top, k.Branch, dest, titleFor(k), source, func(base, result string) (string, error) {
			made, err := h.checkedTree(ctx, &k, base, result, true)
			if err != nil {
				return "", err
			}
			err = h.change(run, func(now *kept) { now.PendingInto, now.PendingSource = dest, source })
			return made, err
		})
	}
	into, err := merge()
	var way *deliver.InTheWay
	if own != "" && errors.As(err, &way) && within(way.Files, shown) {
		into, said, err = goPast(ctx, way, own, merge)
	}
	if err != nil {
		unclear := k.Unclear
		var files []string // none when it was refused for something that no worker can repair
		var conflict *deliver.Conflict
		if errors.As(err, &conflict) {
			files = conflict.Files
		}
		var mine []string // none when no click can help
		if way = nil; errors.As(err, &way) && ownFiles(way).Fit(ctx) {
			mine = way.Files
		}

		_ = h.change(run, func(k *kept) {
			if !errors.Is(err, deliver.Unverified) {
				k.PendingInto, k.PendingSource = "", ""
			}
			k.Unclear = unclear
			k.Conflict, k.InTheWay, k.Refused = files, mine, true
		}) // the sentence has them too
		return Delivery{}, "", err
	}
	unclear := k.Unclear
	err = h.change(run, func(k *kept) {
		k.Unclear = unclear
		k.accepted(into)
	})
	h.clear(ctx, k)
	h.acceptEarlier(ctx, k, into, source)
	if held && h.needs.FollowTree != nil {
		if refresh := h.needs.FollowTree(ctx); refresh != nil {
			h.happened(about{what: "merge", run: run, title: title, chat: chat}, "The branch was merged, but the map could not be refreshed.")
		}
	}
	h.wake() // work that waits for this one can start
	h.happened(about{what: "merge", run: run, title: k.Task.Title, chat: chat}, "finished")
	if err != nil {
		err = fmt.Errorf("The work is in your branch %s now, but the list of runs could not be saved and does not show it.", into)
	}
	return Delivery{Branch: k.Branch, Into: into}, said, err
}

// Decline leaves the user's branch as it is. The run's branch is kept and named, and is
// empty when the run never began. A result that this run went on from waits for the user
// again, but not when its merge was refused and this run was to repair that: then it is
// declined too, as are earlier tries that did not come to their end. Each can still be
// accepted.
func (h *Head) Decline(ctx context.Context, run string) (Delivery, error) {
	return h.decline(ctx, run, false)
}

func (h *Head) decline(ctx context.Context, run string, chat bool) (Delivery, error) {
	held, _, err := h.tree()
	if err != nil {
		return Delivery{}, err
	}
	if held {
		unlock, err := h.projectLock()
		if err != nil {
			return Delivery{}, err
		}
		defer unlock()
	}
	defer h.wake()
	h.folders.Lock()
	defer h.folders.Unlock()
	k, err := h.ended(run)
	if err != nil && (k.Branch != "" || k.State != RunStopped && k.State != RunFailed) {
		return Delivery{}, err
	}
	if k.State == RunAccepted {
		return Delivery{}, errors.New("This work is already in your branch " + k.Into + ".")
	}
	all, _ := h.everyRun() // without it only the earlier versions stay as they are
	h.clear(context.WithoutCancel(ctx), k)
	err = h.change(run, func(k *kept) { k.State = RunDeclined; k.PendingInto, k.PendingSource = "", "" })
	for _, old := range all {
		if err == nil && old.State != RunAccepted && old.PendingSource == "" && old.Newer == run && (old.Refused || old.State == RunStopped || old.State == RunFailed) {
			h.clear(context.WithoutCancel(ctx), old)
			_ = h.change(old.ID, func(k *kept) { k.State = RunDeclined; k.PendingInto, k.PendingSource = "", "" })
		}
	}
	h.happened(about{what: "decline", run: run, title: k.Task.Title, chat: chat}, "finished")
	if err != nil {
		err = errors.New("The work is put aside and kept, but the list of runs could not be saved and does not show it.")
	}
	return Delivery{Branch: k.Branch}, err
}

// mergeable says why the work of a run is not to be merged as it is, or nothing.
func (h *Head) mergeable(ctx context.Context, k kept, tip string) error {
	if marked, check := rework.Marked(ctx, git.Run, k.Top, tip, k.Solve); check != nil {
		return check
	} else if len(marked) > 0 {
		return errors.New("Nothing was merged. " + marksLeft(marked))
	}
	if files, _, _, err := deliver.Count(ctx, git.Run, k.Top, k.Base, tip); err == nil && files == 0 {
		return errors.New("This worker changed nothing, so there is nothing to merge.")
	}
	return nil
}

// clear removes the folder of a run; its branch stays.
func (h *Head) clear(ctx context.Context, k kept) {
	if k.Path != "" && (k.Branch == "" || h.workers.Owns(ctx, k.folder())) {
		h.workers.Clear(ctx, k.Top, k.Path)
	}
}

// acceptEarlier marks the runs that the merged one went on from: their work is in
// the user's branch with it.
func (h *Head) acceptEarlier(ctx context.Context, k kept, into, tip string) {
	var err error
	for seen := map[string]bool{k.ID: true}; err == nil && k.From != "" && !seen[k.From]; {
		seen[k.From] = true
		var old kept
		if old, err = h.load(k.From); err != nil || old.State == RunAccepted || old.State == Running || old.Branch == "" {
			return
		}
		_ = h.unsignEnded(ctx, old) // an earlier version left it as it was, and then it is not the one that was merged
		if at, err := deliver.Tip(ctx, git.Run, old.Top, old.Branch); err != nil || !deliver.Has(ctx, git.Run, old.Top, at, tip) {
			return
		}
		h.clear(ctx, old)
		_ = h.change(old.ID, func(k *kept) { k.accepted(into) })
		k = old
	}
}

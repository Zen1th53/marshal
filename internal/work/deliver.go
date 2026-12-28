package work

import (
	"context"
	"errors"
	"fmt"
	"slices"

	"github.com/Zen1th53/marshal/internal/work/connect"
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
	tip, err := deliver.Tip(ctx, deliver.Git(h.workers.Git), k.Top, k.Branch)
	if err != nil {
		return Diff{}, err
	}
	if k.Joined != "" && tip == k.Commit {
		if k.JoinBase != "" {
			k.Base = k.JoinBase
		}
		tip = k.Joined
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

var staleDecision = errors.New("The work changed since this choice was shown. Check the latest version and choose again.")

// Decide applies a window click to the version that was displayed. Pass the
// Run.Decision and InTheWay from that view. An empty own leaves local edits alone.
func (h *Head) Decide(ctx context.Context, run, decision string, accept bool, own OwnWay, shown []string) (Delivery, string, error) {
	if decision == "" {
		return Delivery{}, "", staleDecision
	}
	if !accept {
		d, err := h.decline(ctx, run, false, decision)
		return d, "", err
	}
	if own != "" && own != OwnCommit && own != OwnAside {
		return Delivery{}, "", errors.New("Marshal does not know what to do with your changes.")
	}
	return h.accept(ctx, run, own, false, slices.Clone(shown), decision)
}

// A delivery is synchronous but can outlive its window. Register it before
// taking the project lock so Close waits for the last durable decision.
func (h *Head) startDelivery() error {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.closed {
		return errors.New("Marshal is closing.")
	}
	h.wait.Add(1)
	return nil
}

// notYet is an ErrNotYet that tells the user what to choose.
type notYet string

func (n notYet) Error() string { return string(n) }
func (n notYet) Unwrap() error { return ErrNotYet }

// connectingAgain is an ErrConnectingAgain that tells the user what goes on.
type connectingAgain string

func (c connectingAgain) Error() string { return string(c) }
func (c connectingAgain) Unwrap() error { return ErrConnectingAgain }

// OwnWay is what happens to changes of the user that stand in the way of a merge.
type OwnWay string

const (
	OwnCommit OwnWay = "commit" // they become a commit of the user's branch
	// OwnAside puts them on a branch of their own and takes them out of the folder. That
	// branch is among Branches. After Bring it is accepted like the work of a worker, and as
	// both changed the same files, that can be a conflict, which a worker can solve.
	OwnAside OwnWay = "aside"
)

func (h *Head) accept(ctx context.Context, run string, own OwnWay, chat bool, shown []string, decision string) (_ Delivery, said string, err error) {
	if err := h.startDelivery(); err != nil {
		return Delivery{}, "", err
	}
	defer h.wait.Done()
	conversation, _ := ctx.Value(conversationKey{}).(string)
	notice := about{what: "merge", run: run, chat: chat, terms: Terms{conversation: conversation}}
	defer func() {
		switch {
		case errors.Is(err, ErrConnectingAgain), errors.Is(err, ErrNotYet):
			h.happened(notice, "has to wait: "+err.Error())
		case err != nil:
			h.happened(notice, "failed: "+err.Error())
		}
	}()
	held, _, err := h.tree()
	if err != nil {
		return Delivery{}, "", err
	}
	if k, err := h.load(run); err == nil { // for what is told when it ends here
		notice.title = k.Task.Title
		if k.MergeChat {
			notice.chat, notice.terms.conversation = true, k.MergeConversation
		}
	}
	compiledOn, err := h.tellUnbuilt(ctx, run, decision)
	if err != nil {
		return Delivery{}, "", err
	}
	unlock, err := h.lockWork()
	if err != nil {
		return Delivery{}, "", err
	}
	defer unlock()
	h.folders.Lock()
	defer h.folders.Unlock()
	k, err := h.ended(run)
	if err != nil {
		return Delivery{}, "", err
	}
	notice.title = k.Task.Title
	ctx = context.WithoutCancel(ctx) // a merge is not left half way
	if k.State == RunAccepted {
		return Delivery{Branch: k.Branch, Into: k.Into}, "", nil
	}
	all, err := h.everyRun()
	if err != nil {
		return Delivery{}, "", err
	}
	at := slices.IndexFunc(all, func(saved kept) bool { return saved.ID == run })
	if at < 0 {
		return Delivery{}, "", errors.New("The run could not be verified.")
	}
	k = all[at]
	if decision != "" && k.decision() != decision {
		return Delivery{}, "", staleDecision
	}
	if k.Newer != "" || k.Reviewing {
		return Delivery{}, "", errors.New("The work has a newer version or a review in progress. Check the list before accepting.")
	}
	if k.MergeChat {
		notice.chat = true
		notice.terms.conversation = k.MergeConversation
	}

	if held {
		if err := k.failedJoin(); err != nil {
			return Delivery{}, "", err
		}
		if decision != "" && k.State == RunFinished && len(k.Breaks) > 0 && len(k.Join) > 0 && k.ConnectBranch == nil {
			if err := h.saveChoice(run, decision, func(now *kept) error {
				now.WorkerBreaks, now.Breaks = now.Breaks, nil
				return nil
			}); err != nil {
				return Delivery{}, "", err
			}
			return Delivery{}, "", notYet(connectFirst + " What the check found is still on the card.")
		}
		if k.Owner == "" {
			if k.Scope, err = h.resolve(ctx, k.Task); err != nil {
				return Delivery{}, "", err
			}
		}
		if !k.Brought {
			owner, err := h.reservation(k)
			if err != nil {
				return Delivery{}, "", err
			}
			if owner == "" {
				return Delivery{}, "", errors.New("Another worker has this branch. Accept or decline its work first.")
			}
		}
	} else {
		k.Scope = TreeHead{}
	}
	expected := k.ReviewTip
	if k.Review != nil && k.ReviewJoin != k.Joined {
		return Delivery{}, "", errors.New("The connection changed after review. Review the work again before accepting it.")
	}
	if k.ConnectBranch != nil && *k.ConnectBranch {
		if !held || k.Joined == "" || k.Commit == "" || k.Scope.Folder == "" || len(k.Join) == 0 {
			return Delivery{}, "", errors.New("The connection is not ready. Connect the branch again or keep it separate.")
		}
		if expected != "" && expected != k.Commit {
			return Delivery{}, "", deliver.SourceChanged
		}
		expected = k.Commit
	}
	if decision != "" && k.Review == nil {
		expected = k.Commit
		if expected == "" {
			return Delivery{}, "", deliver.SourceChanged
		}
	}
	if k.Review != nil && expected == "" {
		return Delivery{}, "", deliver.SourceChanged
	}
	if expected != "" {
		if tip, err := deliver.Tip(ctx, deliver.Git(h.workers.Git), k.Top, k.Branch); err != nil || tip != expected {
			return Delivery{}, "", deliver.SourceChanged
		}
	}
	if err := h.namelessMerge(ctx, k); err != nil {
		return Delivery{}, "", err
	}
	if err := h.unsignEnded(ctx, k); err != nil {
		return Delivery{}, "", fmt.Errorf("Nothing was merged. %w", err)
	}
	source, err := deliver.Tip(ctx, deliver.Git(h.workers.Git), k.Top, k.Branch)
	if err != nil {
		return Delivery{}, "", err
	}
	if expected != "" && source != expected {
		return Delivery{}, "", deliver.SourceChanged
	}
	if err := h.mergeable(ctx, k, source); err != nil {
		return Delivery{}, "", err
	}
	dest, err := deliver.Into(ctx, deliver.Git(h.workers.Git), k.Top, k.Into)
	if err != nil {
		return Delivery{}, "", err
	}
	if compiledOn != "" {
		if tip, err := deliver.Tip(ctx, deliver.Git(h.workers.Git), k.Top, dest); err != nil || tip != compiledOn {
			return Delivery{}, "", staleDecision // it moved while the compiler ran
		}
	}
	merge := func() (string, error) {
		var release func()
		defer func() {
			if release != nil {
				release()
			}
		}()
		return deliver.Merge(ctx, deliver.Git(h.workers.Git), putFiles, k.Top, k.Branch, dest, titleFor(k), source, func(base, result string) (string, error) {
			return h.checkedTree(ctx, &k, base, result, true)
		}, func(c deliver.Checkout) error {
			// Readers must not try to finish a checkout while Git is applying it.
			unlock, err := h.lockRecords()
			if err != nil {
				return err
			}
			release = unlock
			now, err := h.load(run)
			if err != nil {
				return err
			}
			now.PendingInto, now.PendingSource, now.Checkout = dest, source, c
			now.PendingTree = k.PendingTree
			return h.save(now)
		})
	}
	into, err := merge()
	var way *deliver.InTheWay
	if own != "" && errors.As(err, &way) && within(way.Files, shown) {
		into, said, err = goPast(ctx, way, own, merge, func(branch string) error {
			return h.change(run, func(saved *kept) { saved.LocalBranch = branch })
		})
	}
	if err != nil {
		joined := k.Joined
		breaks := k.Breaks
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

		var retry kept
		saved := h.change(run, func(k *kept) {
			if !errors.Is(err, deliver.Unverified) {
				k.clearPending()
			}
			k.LocalBranch = ""
			if k.Joined == joined {
				k.Breaks = breaks
				k.Unclear = unclear
			}
			k.Conflict, k.InTheWay, k.Refused = files, mine, true
			if now := (*foundAtMerge)(nil); errors.As(err, &now) {
				k.FoundWith = now.with
			}
			retry = *k
		})
		if saved == nil && errors.Is(err, connect.Conflict) && h.needs.Engine.OpenFor != nil && retry.ConnectBranch == nil {
			// The new job checks this version again after delivery releases the project lock.
			if _, startErr := h.beginJoin(ctx, retry, "", true); startErr == nil {
				// Windows and lists keep this sentence, so it has to be true after the job has ended too.
				err = connectingAgain("The connection no longer fits. Your branch " + dest + " changed after it was made, so nothing was merged. Marshal started to make the connection again. The card of this work says how that ended, and you can choose Accept there.")
			}
		}
		return Delivery{}, "", err
	}
	err = h.change(run, func(now *kept) {
		now.LocalBranch = ""
		// A reader may already have completed this delivery under the record lock.
		if now.State == RunAccepted {
			return
		}
		if held {
			h.updateMap(ctx, notice, k)
		}
		now.Unclear = k.Unclear
		now.Commit = source
		now.accepted(into)
	})
	if err == nil {
		h.clear(ctx, k)
	}
	h.acceptEarlier(ctx, k, into, source)
	h.wake() // work that waits for this one can start
	h.happened(notice, "finished")
	if err != nil {
		err = fmt.Errorf("The work is in your branch %s now, but the list of runs could not be saved and does not show it.", into)
	}
	return Delivery{Branch: k.Branch, Into: into}, said, err
}

func (h *Head) decline(ctx context.Context, run string, chat bool, decision string) (Delivery, error) {
	if err := h.startDelivery(); err != nil {
		return Delivery{}, err
	}
	defer h.wait.Done()
	_, _, err := h.tree()
	if err != nil {
		return Delivery{}, err
	}
	unlock, err := h.lockWork()
	if err != nil {
		return Delivery{}, err
	}
	defer unlock()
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
	all, err := h.everyRun()
	if err != nil {
		return Delivery{}, err
	}
	for _, saved := range all {
		if saved.ID == run && decision != "" && decision != saved.decision() {
			return Delivery{}, staleDecision
		}
		if saved.ID == run && saved.Newer != "" {
			return Delivery{}, errors.New("This work has a newer version. Check the list before declining it.")
		}
	}
	err = h.change(run, func(k *kept) {
		k.State = RunDeclined
		k.dropMergeWords()
		k.clearPending()
	})
	if err != nil {
		return Delivery{}, errors.New("The decision could not be saved. The work was left in place.")
	}
	if k.JoinJob != "" && k.Joined == "" {
		h.Stop(k.JoinJob)
	}
	h.clear(context.WithoutCancel(ctx), k)
	for _, old := range all {
		if err == nil && old.State != RunAccepted && old.PendingSource == "" && old.Newer == run && (old.Refused || old.State == RunStopped || old.State == RunFailed) {
			err = h.change(old.ID, func(k *kept) {
				k.State = RunDeclined
				k.dropMergeWords()
				k.clearPending()
			})
			if err == nil {
				h.clear(context.WithoutCancel(ctx), old)
			}
		}
	}
	if err == nil {
		if said := h.dropFolder(context.WithoutCancel(ctx), k); said != "" {
			_ = h.change(run, func(k *kept) { k.Folder = said }) // else only the sentence is missing
		}
	}
	h.happened(about{what: "decline", run: run, title: k.Task.Title, chat: chat}, "finished")
	if err != nil {
		err = errors.New("The work was declined, but an earlier version could not be updated.")
	}
	return Delivery{Branch: k.Branch}, err
}

// mergeable says why the work of a run is not to be merged as it is, or nothing.
func (h *Head) mergeable(ctx context.Context, k kept, tip string) error {
	if marked, check := rework.Marked(ctx, rework.Git(h.workers.Git), k.Top, tip, k.Solve); check != nil {
		return check
	} else if len(marked) > 0 {
		return errors.New("Nothing was merged. " + marksLeft(marked))
	}
	if files, _, _, err := deliver.Count(ctx, deliver.Git(h.workers.Git), k.Top, k.Base, tip); err != nil {
		return err
	} else if files == 0 {
		return errors.New("This worker changed nothing, so there is nothing to merge.")
	}
	return nil
}

// clear removes the folder of a run; its branch stays.
func (h *Head) clear(ctx context.Context, k kept) {
	if k.Path != "" && k.Branch != "" && h.workers.Owns(ctx, k.folder()) {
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
		if at, err := deliver.Tip(ctx, deliver.Git(h.workers.Git), old.Top, old.Branch); err != nil || !deliver.Has(ctx, git.Run, old.Top, at, tip) {
			return
		}
		h.clear(ctx, old)
		_ = h.change(old.ID, func(k *kept) { k.accepted(into) })
		k = old
	}
}

func (h *Head) finishPending(ctx context.Context, k *kept) {
	if k.PendingTree != nil {
		h.updateMap(ctx, about{what: "merge", run: k.ID, title: k.Task.Title}, *k)
	}
	k.accepted(k.PendingInto)
}

func (h *Head) updateMap(ctx context.Context, notice about, k kept) {
	if len(k.Breaks) > 0 && k.PendingTree != nil && h.needs.AcceptedBreaks != nil {
		if e := h.needs.AcceptedBreaks(ctx, *k.PendingTree, k.Breaks); e != nil {
			h.happened(notice, "The work was accepted, but the map could not record the accepted rule breaks.")
		}
	}
	if h.needs.FollowTree != nil {
		if refresh := h.needs.FollowTree(ctx); refresh != nil {
			h.happened(notice, "The work was accepted, but the map could not be refreshed.")
		}
	}
}

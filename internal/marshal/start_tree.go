package marshal

import (
	"context"
	"errors"
	"io/fs"
	"path"
	"slices"
	"time"

	"github.com/Zen1th53/marshal/internal/architecture"
)

// The click on "Start this tree". What it does is written down before it is done, so that
// Marshal can end at any moment and the same click goes on from there.

// startingTree is what is known before the first file is written.
type startingTree struct {
	Plan   architecture.TreePlan
	Before []string // of what a new tree brings, the names that were there already
	Since  time.Time
}

// startTree makes the folders and their cards, their commit, and then sends the request that
// the tree was planned for. What failed is tried again by the same click; nothing is done twice.
func (r *root) startTree(version int) error {
	return r.clicked(r.sinceShown(version, planSince), func(ctx context.Context, now standing) error {
		var first firstWork
		if _, err := r.keptTree(treeFirst, &first); err != nil {
			return err
		}
		if first.Plan == nil {
			if err := r.makeTree(ctx, &first, now.Held); err != nil {
				return err
			}
		} else if err := r.commitTree(ctx); err != nil {
			return err
		}
		r.wantNothing()
		if err := r.sendFirst(first.Message); err != nil {
			return errors.New("The tree is there, but your request was not sent. " + sentence(err.Error()))
		}
		return r.dropTree(treeFirst)
	})
}

func (r *root) makeTree(ctx context.Context, first *firstWork, held bool) error {
	var made []string
	var failed error
	if begun := first.Starting; begun != nil && (held || len(r.madeSince(*begun)) > 0) { // it was cut off
		if !held || !r.madeWhole(begun.Plan) {
			return errors.New("Marshal ended while it made this tree, and a part of it is missing. Take the new folder “" + newRoot + "” and the new files TREE.md and go.mod out of the project, then press “" + begun.Plan.Start + "” again.")
		}
		made = r.madeSince(*begun)
	} else {
		plan, err := r.mapped.TreePlan()
		if err != nil {
			return err
		}
		first.Starting = &startingTree{Plan: plan, Before: r.thereBefore(), Since: time.Now()}
		if r.keepTree(treeFirst, *first) != nil {
			return errors.New("Marshal could not write down that this tree begins, so nothing was made. Look whether the disk is full, then try again.")
		}
		start, err := r.mapped.StartTree(ctx)
		if len(start.Made) == 0 && err != nil { // nothing was made
			first.Starting = nil
			_ = r.keepTree(treeFirst, *first)
			return err
		}
		made, failed = start.Made, err
	}
	if len(made) > 0 {
		if err := r.keepTree(treeCommit, uncommitted{Made: made}); err != nil {
			return errors.New("The tree is there, but Marshal could not remember its files. Press “" + first.Starting.Plan.Start + "” again.")
		}
	}
	first.Plan, first.Starting = &first.Starting.Plan, nil
	if r.keepTree(treeFirst, *first) != nil {
		return errors.New("The tree is there, but Marshal could not remember your request. Press “" + first.Plan.Start + "” again.")
	}
	return r.commitMade(ctx, nil, nil, failed)
}

// newRoot is the folder in which the architecture branch begins a new tree. Beside it stand
// the rules, and the module of a Go project.
const newRoot = "src"

// startOfTree is the choice that the architecture branch keeps for a tree that Marshal made.
const startOfTree = "Start this tree"

func besideRoot() []string { return []string{"TREE.md", "go.mod"} }

func (r *root) thereBefore() (names []string) {
	for _, name := range append(besideRoot(), newRoot) {
		if _, err := fs.Lstat(r.files(), name); err == nil {
			names = append(names, name)
		}
	}
	return names
}

// madeSince are the files of a tree whose making was cut off. What came later is the user's.
func (r *root) madeSince(begun startingTree) (made []string) {
	take := func(name string) {
		info, err := fs.Stat(r.files(), name)
		if err == nil && info.Mode().IsRegular() && info.ModTime().After(begun.Since.Add(-2*time.Second)) && info.ModTime().Before(begun.Since.Add(time.Minute)) {
			made = append(made, name)
		}
	}
	for _, name := range besideRoot() {
		if !slices.Contains(begun.Before, name) {
			take(name)
		}
	}
	if slices.Contains(begun.Before, newRoot) {
		return made
	}
	folders := []string{newRoot}
	for _, b := range begun.Plan.Branches {
		folders = append(folders, path.Join(newRoot, b.Address))
	}
	for _, folder := range folders {
		all, _ := fs.ReadDir(r.files(), folder)
		for _, e := range all {
			take(path.Join(folder, e.Name()))
		}
	}
	return made
}

// madeWhole says whether each branch of the plan has its card.
func (r *root) madeWhole(plan architecture.TreePlan) bool {
	return !slices.ContainsFunc(plan.Branches, func(b architecture.TreeBranch) bool {
		_, err := fs.Stat(r.files(), path.Join(newRoot, b.Address, "node.json"))
		return err != nil
	})
}

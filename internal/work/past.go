package work

import (
	"context"
	"errors"
	"fmt"
	"slices"

	"github.com/Zen1th53/marshal/internal/work/aside"
	"github.com/Zen1th53/marshal/internal/work/deliver"
	"github.com/Zen1th53/marshal/internal/work/git"
	"github.com/Zen1th53/marshal/internal/work/temporary"
)

func ownFiles(w *deliver.InTheWay) aside.Files {
	return aside.Files{Git: git.Run, With: func(index string) aside.Git { return git.With(index) }, Temporary: temporary.Make,
		Folder: w.Folder, Base: w.Tip, Names: w.Files, Branch: w.Into}
}

func within(files, shown []string) bool {
	return !slices.ContainsFunc(files, func(name string) bool { return !slices.Contains(shown, name) })
}

// goPast takes the user's own changes out of the way of a merge and then merges.
func goPast(ctx context.Context, w *deliver.InTheWay, own OwnWay, merge func() (string, error), recorders ...func(string) error) (into, said string, err error) {
	// Record where to look before a commit or backup can change the checkout.
	record := func(branch string) error {
		for _, save := range recorders {
			if err := save(branch); err != nil {
				return err
			}
		}
		return nil
	}
	files, names := ownFiles(w), someOf(w.Files)
	if !files.Fit(ctx) {
		return "", "", w
	}
	title := "Changes to " + names
	if own == OwnAside {
		title = "Changes put aside: " + names
	}
	k, err := files.Keep(ctx, title)
	if err != nil {
		return "", "", err
	}
	if own == OwnCommit {
		if err := record(w.Into); err != nil {
			return "", "", err
		}
		if err := files.Commit(ctx, k, w.Into); err != nil {
			return "", "", err
		}
		said = fmt.Sprintf("Your changes in %s are in a commit on your branch %s now.", names, w.Into)
		if into, err = merge(); err != nil {
			return "", "", fmt.Errorf("%s %w", said, err)
		}
		return into, said, nil
	}
	branch := "put-aside-" + newID()
	if err := record(branch); err != nil {
		return "", "", err
	}
	if err := files.Aside(ctx, k, branch); err != nil {
		return "", "", err
	}
	if into, err = merge(); err != nil {
		if errors.Is(err, deliver.Unverified) {
			return "", "", fmt.Errorf("%w Your changes are on the branch %s.", err, branch)
		}
		if back := files.Back(ctx, k, branch); back != nil {
			err = fmt.Errorf("%w %w", err, back)
		}
		return "", "", err
	}
	return into, fmt.Sprintf("Your changes in %s are on the branch %s now. You find it under Tasks on the page and under Functions in the terminal: take it in there and accept it like the work of a worker. Where both changed the same places, a worker can bring them together.", names, branch), nil
}

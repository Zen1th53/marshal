package prepare

import (
	"context"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
)

const CommitTitle = "Update the project tree"

// CommitTree accepts individual project files. Literal pathspecs keep names
// with Git pattern characters exact. --only excludes unrelated staged work.
func CommitTree(ctx context.Context, git Git, folder string, made, changed []string, before ...func() error) error {
	files := slices.Concat(made, changed)
	if len(files) == 0 {
		return nil
	}
	for _, file := range files {
		if !fs.ValidPath(file) || strings.Contains(file, "\\") {
			return errors.New("A tree file is outside the project.")
		}
		info, err := os.Lstat(filepath.Join(folder, file))
		if err != nil || !info.Mode().IsRegular() {
			return errors.New("A tree file is missing or is not a regular file.")
		}
	}
	if offer := Look(ctx, git, folder); offer != nil && offer.fresh {
		if _, _, code := git(ctx, folder, "init", "--quiet"); code != 0 {
			return errors.New("Git could not prepare this folder for the project tree.")
		}
	} else {
		// A retry after a successful commit must leave even the index alone.
		// Diff alone misses untracked files.
		clean := func(args ...string) bool {
			_, _, code := git(ctx, folder, append(append([]string{"--literal-pathspecs"}, args...), files...)...)
			return code == 0
		}
		if clean("ls-files", "--error-unmatch", "--") && clean("diff", "--quiet", "--no-ext-diff", "HEAD", "--") {
			return nil
		}
	}
	for _, check := range before {
		if err := check(); err != nil {
			return err
		}
	}
	if _, says, code := git(ctx, folder, append([]string{"--literal-pathspecs", "add", "--"}, files...)...); code != 0 {
		if strings.HasPrefix(says, "Git could not find the filter program ") {
			return errors.New(says)
		}
		return errors.New("Git could not stage the agreed tree files.")
	}
	args := []string{"--literal-pathspecs", "commit", "--only", "--quiet", "--no-verify", "--no-gpg-sign", "-m", CommitTitle, "--"}
	if _, says, code := git(ctx, folder, append(args, files...)...); code != 0 {
		if strings.HasPrefix(says, "Git could not find the filter program ") {
			return errors.New(says)
		}
		return errors.New("Git could not commit the agreed tree files.")
	}
	return nil
}

// DropTree commits that files of the tree are gone, together with the cards that changed for it. When
// that cannot be, all of them are put back as they are in the last commit.
func DropTree(ctx context.Context, git Git, folder string, gone, changed []string) error {
	files := slices.Concat(gone, changed)
	for _, file := range files {
		if !fs.ValidPath(file) || strings.Contains(file, "\\") {
			return errors.New("A tree file is outside the project.")
		}
	}
	with := func(args ...string) bool {
		_, _, code := git(ctx, folder, slices.Concat([]string{"--literal-pathspecs"}, args, []string{"--"}, files)...)
		return code == 0
	}
	if with("add") && with("commit", "--only", "--quiet", "--no-verify", "--no-gpg-sign", "-m", CommitTitle) {
		return nil
	}
	if !with("restore", "--source=HEAD", "--staged", "--worktree") {
		return errors.New("Git could not commit that the folder is gone, and could not put its files back. They are in your last commit.")
	}
	return errors.New("Git could not commit that it is gone.")
}

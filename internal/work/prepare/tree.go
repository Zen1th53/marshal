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

// CommitTree accepts individual project files. Literal pathspecs keep names
// with Git pattern characters exact. --only excludes unrelated staged work.
func CommitTree(ctx context.Context, git Git, folder string, made, changed []string) error {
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
	}
	if _, _, code := git(ctx, folder, append([]string{"--literal-pathspecs", "add", "--"}, files...)...); code != 0 {
		return errors.New("Git could not stage the agreed tree files.")
	}
	args := []string{"--literal-pathspecs", "commit", "--only", "--quiet", "--no-verify", "--no-gpg-sign", "-m", "Update the project tree", "--"}
	if _, _, code := git(ctx, folder, append(args, files...)...); code != 0 {
		return errors.New("Git could not commit the agreed tree files.")
	}
	return nil
}

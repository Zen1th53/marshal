package aside

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
)

// Git runs git in a folder: what it printed, what it complained about, and its
// exit code, or -1 when it did not run.
type Git func(ctx context.Context, dir string, args ...string) (out, says string, code int)

// Files are files of the user with changes that are in no commit.
type Files struct {
	Git Git
	// With gives a git with a list of files of its own, and Temporary makes the folder for
	// that list and says how to remove it.
	With      func(index string) Git
	Temporary func() (folder string, remove func(), err error)

	Folder string   // the top of the repository, where the branch is open
	Base   string   // the last commit of that branch
	Names  []string // relative to Folder
}

// Kept is a commit on top of Base with the files as they were. It is on no branch yet.
type Kept struct{ Commit, tree string }

// on is git with these files at the end, each taken by its letters alone.
func (f Files) on(ctx context.Context, git Git, args ...string) (string, string, int) {
	return git(ctx, f.Folder, slices.Concat([]string{"--literal-pathspecs"}, args, []string{"--"}, f.Names)...)
}

// Fit reports whether a commit can keep all that is there. It cannot when one of them is
// a folder, when git is told to ignore it, which can be because of a secret in it, or
// when one version is staged and another one is in the folder.
func (f Files) Fit(ctx context.Context) bool {
	for _, name := range f.Names {
		if info, err := os.Lstat(f.path(name)); err == nil && info.IsDir() || err != nil && !errors.Is(err, os.ErrNotExist) {
			return false
		}
	}
	// This command takes names by their letters anyway, and refuses to be told so.
	if _, _, code := f.Git(ctx, f.Folder, append([]string{"check-ignore", "--"}, f.Names...)...); code != 1 {
		return false
	}
	staged, _, one := f.on(ctx, f.Git, "diff", "--cached", "--name-only", "-z")
	loose, _, other := f.on(ctx, f.Git, "diff", "--name-only", "-z")
	return one == 0 && other == 0 && !slices.ContainsFunc(names(loose), func(name string) bool { return slices.Contains(names(staged), name) })
}

// Keep makes the commit. Nothing of the user is touched.
func (f Files) Keep(ctx context.Context, title string) (Kept, error) {
	failed := errors.New("Nothing was changed, because Git could not put your changes into a commit.")
	tree, ok := f.tree(ctx)
	if !ok {
		return Kept{}, failed
	}
	made, _, code := f.Git(ctx, f.Folder, "commit-tree", tree, "-p", f.Base, "-m", title)
	if code != 0 {
		return Kept{}, failed
	}
	return Kept{strings.TrimSpace(made), tree}, nil
}

// tree is Base with these files as they are now.
func (f Files) tree(ctx context.Context) (string, bool) {
	folder, remove, err := f.Temporary()
	if err != nil {
		return "", false
	}
	defer remove()
	own := f.With(filepath.Join(folder, "index"))
	if _, _, code := own(ctx, f.Folder, "read-tree", f.Base); code != 0 {
		return "", false
	}
	if _, _, code := f.on(ctx, own, "add", "--all"); code != 0 {
		return "", false
	}
	tree, _, code := own(ctx, f.Folder, "write-tree")
	return strings.TrimSpace(tree), code == 0
}

// Commit puts the commit on the user's branch. The files stay as they are, and so does
// everything else that is staged or changed. After an error nothing is changed.
func (f Files) Commit(ctx context.Context, k Kept, branch string) error {
	ref := "refs/heads/" + branch
	if _, _, code := f.Git(ctx, f.Folder, "update-ref", "-m", "commit", ref, k.Commit, f.Base); code != 0 {
		return errors.New("Nothing was changed, because your branch " + branch + " has moved on meanwhile.")
	}
	if !f.unstage(ctx, k.Commit) {
		f.Git(ctx, f.Folder, "update-ref", "-m", "commit undone", ref, f.Base, k.Commit)
		f.unstage(ctx, f.Base)
		return errors.New("Nothing was changed, because another Git program works in your folder now.")
	}
	return nil
}

// unstage makes git's list of these files the one of a commit.
func (f Files) unstage(ctx context.Context, commit string) bool {
	_, _, code := f.on(ctx, f.Git, "reset", "--quiet", commit)
	return code == 0
}

// Aside puts the commit on a new branch, and then the files back to how they are in Base.
// After an error the files are as before.
func (f Files) Aside(ctx context.Context, k Kept, branch string) error {
	if _, _, code := f.Git(ctx, f.Folder, "update-ref", "-m", "put aside", "refs/heads/"+branch, k.Commit, ""); code != 0 {
		return errors.New("Nothing was changed, because Git could not make a branch for your changes.")
	}
	if now, ok := f.tree(ctx); !ok || now != k.tree {
		f.drop(ctx, k, branch)
		return errors.New("Nothing was changed, because your files were written just now. Try it again.")
	}
	if !f.put(ctx, f.Base) {
		if err := f.Back(ctx, k, branch); err != nil {
			return err
		}
		return errors.New("Nothing was changed, because Git could not put your changes aside.")
	}
	return nil
}

// Back undoes Aside. After an error the branch is still there.
func (f Files) Back(ctx context.Context, k Kept, branch string) error {
	if !f.put(ctx, k.Commit) {
		return errors.New("Your changes could not be put back into your folder. They are on the branch " + branch + ".")
	}
	f.unstage(ctx, f.Base) // else they are only staged
	f.drop(ctx, k, branch)
	return nil
}

func (f Files) drop(ctx context.Context, k Kept, branch string) {
	f.Git(ctx, f.Folder, "update-ref", "-d", "refs/heads/"+branch, k.Commit)
}

// put makes the files, in the folder and in git's list, those of a commit.
func (f Files) put(ctx context.Context, commit string) bool {
	out, _, code := f.on(ctx, f.Git, "ls-tree", "-r", "-z", "--name-only", commit)
	if code != 0 {
		return false
	}
	there := f
	there.Names = names(out)
	if len(there.Names) > 0 {
		if _, _, code := there.on(ctx, f.Git, "checkout", "--quiet", commit); code != 0 {
			return false
		}
	}
	gone := f
	gone.Names = slices.DeleteFunc(slices.Clone(f.Names), func(name string) bool { return slices.Contains(there.Names, name) })
	if len(gone.Names) == 0 {
		return true
	}
	if _, _, code := gone.on(ctx, f.Git, "rm", "--cached", "--quiet", "--force", "--ignore-unmatch"); code != 0 {
		return false
	}
	for _, name := range gone.Names {
		if err := os.Remove(f.path(name)); err != nil && !errors.Is(err, os.ErrNotExist) {
			return false
		}
	}
	return true
}

func (f Files) path(name string) string { return filepath.Join(f.Folder, filepath.FromSlash(name)) }

func names(out string) []string {
	if out == "" {
		return nil
	}
	return strings.Split(strings.TrimSuffix(out, "\x00"), "\x00")
}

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

	Branch string   // expected open branch
	Folder string   // the top of the repository, where the branch is open
	Base   string   // the last commit of that branch
	Names  []string // relative to Folder
}

// Kept is a commit on top of Base with the files as they were. It is on no branch yet.
type Kept struct{ Commit, tree, index string }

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
	// A staged deletion can leave an untracked copy invisible to diff.
	deleted, _, code := f.on(ctx, f.Git, "diff", "--cached", "--no-renames", "--diff-filter=D", "--name-only", "-z")
	if code != 0 {
		return false
	}
	for _, name := range names(deleted) {
		if _, err := os.Lstat(f.path(name)); !errors.Is(err, os.ErrNotExist) {
			return false
		}
	}
	staged, _, one := f.on(ctx, f.Git, "diff", "--cached", "--name-only", "-z")
	loose, _, other := f.on(ctx, f.Git, "diff", "--name-only", "-z")
	return one == 0 && other == 0 && !slices.ContainsFunc(names(loose), func(name string) bool { return slices.Contains(names(staged), name) })
}

var cannotKeep = errors.New("Nothing was changed, because Git could not put your changes into a commit.")

// Keep makes the commit. Nothing of the user is touched.
func (f Files) Keep(ctx context.Context, title string) (Kept, error) {
	tree, err := f.tree(ctx)
	if err != nil {
		return Kept{}, err
	}
	made, _, code := f.Git(ctx, f.Folder, "commit-tree", tree, "-p", f.Base, "-m", title)
	if code != 0 {
		return Kept{}, cannotKeep
	}
	index, _, code := f.Git(ctx, f.Folder, "write-tree")
	if code != 0 {
		return Kept{}, cannotKeep
	}
	return Kept{strings.TrimSpace(made), tree, strings.TrimSpace(index)}, nil
}

// tree is Base with these files as they are now.
func (f Files) tree(ctx context.Context) (string, error) {
	folder, remove, err := f.Temporary()
	if err != nil {
		return "", cannotKeep
	}
	defer remove()
	own := f.With(filepath.Join(folder, "index"))
	if _, _, code := own(ctx, f.Folder, "read-tree", f.Base); code != 0 {
		return "", cannotKeep
	}
	if _, says, code := f.on(ctx, own, "add", "--all"); code != 0 {
		if strings.HasPrefix(says, "Git could not find the filter program ") {
			return "", errors.New(says)
		}
		return "", cannotKeep
	}
	tree, _, code := own(ctx, f.Folder, "write-tree")
	if code != 0 {
		return "", cannotKeep
	}
	return strings.TrimSpace(tree), nil
}

// Commit puts the commit on the user's branch. The files stay as they are, and so does
// everything else that is staged or changed.
func (f Files) Commit(ctx context.Context, k Kept, branch string) error {
	ref := "refs/heads/" + branch
	if !f.open(ctx) || !f.matches(ctx, k.index) {
		return errors.New("Another program changed the staged files. Check the files and try again.")
	}
	if _, _, code := f.Git(ctx, f.Folder, "update-ref", "-m", "commit", ref, k.Commit, f.Base); code != 0 {
		return errors.New("Nothing was changed, because your branch " + branch + " has moved on meanwhile.")
	}
	if !f.matches(ctx, k.index) || !f.unstage(ctx, k.Commit) {
		// A failed path reset leaves the original index or a concurrent edit.
		// Do not reset it again, which could erase the concurrent staging.
		if _, _, code := f.Git(ctx, f.Folder, "update-ref", "-m", "commit undone", ref, f.Base, k.Commit); code != 0 {
			return errors.New("Git could not undo the commit. Check your branch " + branch + " and staged files before continuing.")
		}
		return errors.New("Git could not update the staged files. The commit was undone.")
	}
	return nil
}

// unstage makes git's list of these files the one of a commit.
func (f Files) unstage(ctx context.Context, commit string) bool {
	_, _, code := f.on(ctx, f.Git, "reset", "--quiet", commit)
	return code == 0
}

// Aside puts the commit on a new branch, and then the files back to how they are in Base.
// Keep the backup if Git cannot safely finish the checkout.
func (f Files) Aside(ctx context.Context, k Kept, branch string) error {
	if _, _, code := f.Git(ctx, f.Folder, "update-ref", "-m", "put aside", "refs/heads/"+branch, k.Commit, ""); code != 0 {
		return errors.New("Nothing was changed, because Git could not make a branch for your changes.")
	}
	if now, err := f.tree(ctx); err != nil || now != k.tree || !f.open(ctx) || !f.matches(ctx, k.index) {
		f.drop(ctx, k, branch)
		if err != nil {
			return err
		}
		return errors.New("Nothing was changed, because your files were written just now. Try it again.")
	}
	// Stage only the saved contents so a two-tree checkout can protect
	// newer edits, including files which were untracked.
	// A staged deletion has no path left for add. An unstaged deletion
	// still has an index entry. Never run add with an empty path list.
	list, _, code := f.on(ctx, f.Git, "ls-files", "-z", "--cached", "--others")
	if code == 0 && list != "" {
		stage := f
		stage.Names = names(list)
		_, _, code = stage.on(ctx, f.Git, "add", "--all")
	}
	if code != 0 && f.matches(ctx, k.index) {
		f.drop(ctx, k, branch)
		return errors.New("Nothing was changed, because Git could not stage your changes.")
	}
	if code != 0 || !f.matches(ctx, k.Commit) {
		return f.kept(branch)
	}
	if _, _, code := f.Git(ctx, f.Folder, "read-tree", "-m", "-u", k.Commit, f.Base); code != 0 {
		if f.matches(ctx, k.Commit) && f.unstage(ctx, k.index) {
			return errors.New("Git could not put your changes aside. Your staging was restored and the backup remains on " + branch + ".")
		}
		return f.kept(branch)
	}
	return nil
}

// Back undoes Aside. After an error the branch is still there.
func (f Files) Back(ctx context.Context, k Kept, branch string) error {
	// Check both the index and the folder, including new untracked files.
	status, _, code := f.on(ctx, f.Git, "status", "--porcelain", "-z", "--no-renames", "--untracked-files=all", "--ignored=traditional")
	if code != 0 || status != "" || !f.open(ctx) || !f.matches(ctx, f.Base) {
		return f.kept(branch)
	}
	if _, _, code := f.Git(ctx, f.Folder, "read-tree", "-m", "-u", f.Base, k.Commit); code != 0 || !f.matches(ctx, k.Commit) || !f.unstage(ctx, k.index) {
		return f.kept(branch)
	}
	f.drop(ctx, k, branch)
	return nil
}

func (f Files) open(ctx context.Context) bool {
	ref, _, code := f.Git(ctx, f.Folder, "symbolic-ref", "--quiet", "HEAD")
	if code != 0 || strings.TrimSpace(ref) != "refs/heads/"+f.Branch {
		return false
	}
	tip, _, code := f.Git(ctx, f.Folder, "rev-parse", "--verify", "HEAD^{commit}")
	return code == 0 && strings.TrimSpace(tip) == f.Base
}

func (f Files) matches(ctx context.Context, tree string) bool {
	_, _, code := f.on(ctx, f.Git, "diff", "--cached", "--quiet", tree)
	return code == 0
}

func (f Files) drop(ctx context.Context, k Kept, branch string) {
	f.Git(ctx, f.Folder, "update-ref", "-d", "refs/heads/"+branch, k.Commit)
}

func (f Files) kept(branch string) error {
	return errors.New("Your changes are on the branch " + branch + " because Git could not safely restore the files and staging in " + f.Folder + ".")
}

func (f Files) path(name string) string { return filepath.Join(f.Folder, filepath.FromSlash(name)) }

func names(out string) []string {
	if out == "" {
		return nil
	}
	return strings.Split(strings.TrimSuffix(out, "\x00"), "\x00")
}

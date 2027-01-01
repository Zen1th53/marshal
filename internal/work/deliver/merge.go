package deliver

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"unicode"
)

// Unverified leaves the delivery intent in place until ancestry can be checked.
var Unverified = errors.New("Git updated the destination but could not verify it. Check the branch before trying again.")

// SourceChanged requires a new decision for the new commit.
var SourceChanged = errors.New("The source branch has changed. Review the new changes before accepting.")

// Checkout records the exact transition before Git updates an open checkout.
type Checkout struct{ Folder, Base, Result string }

// LeftFiles marks an interrupted checkout with changes that cannot safely be undone.
var LeftFiles = errors.New("An interrupted merge may have left files from this work in the folder. Check the changes before continuing.")

// Finish advances only the named branch when a completed checkout was
// interrupted before its ref update. With the old index, undo only verified writes.
func (c Checkout) Finish(ctx context.Context, git Git, branch string) (bool, error) {
	failed := errors.New("Git could not verify the interrupted checkout. Check your staged files before continuing.")
	if !onBranch(ctx, git, c.Folder, branch, c.Base) {
		return false, failed
	}
	paths, _, code := git(ctx, c.Folder, "diff-tree", "-r", "-z", "--name-only", "--no-renames", c.Base, c.Result)
	if code != 0 {
		return false, failed
	}
	if paths == "" {
		return false, nil
	}
	matches := func(tree string) (bool, error) {
		for batch := range slices.Chunk(split(paths), 64) {
			_, _, code := git(ctx, c.Folder, append([]string{"--literal-pathspecs", "diff", "--cached", "--quiet", "--no-ext-diff", tree, "--"}, batch...)...)
			if code == 1 {
				return false, nil
			}
			if code != 0 {
				return false, failed
			}
		}
		return true, nil
	}
	if before, err := matches(c.Base); err != nil {
		return false, err
	} else if before {
		files, known := Own(ctx, git, c.Folder, split(paths))
		if !known {
			return false, LeftFiles
		}
		var warning error
		for _, file := range files {
			if !c.restore(ctx, git, branch, file) {
				warning = LeftFiles
			}
		}
		return false, warning
	}
	if after, err := matches(c.Result); !after || err != nil {
		return false, failed
	}
	if !onBranch(ctx, git, c.Folder, branch, c.Base) {
		return false, failed
	}
	if _, _, code := git(ctx, c.Folder, "update-ref", "-m", "finish interrupted merge", "refs/heads/"+branch, c.Result, c.Base); code != 0 {
		return false, failed
	}
	return true, nil
}

// The index still holds Base. Compare raw bytes and permissions so a
// filter or a later edit cannot make a different file look like Result.
func (c Checkout) restore(ctx context.Context, git Git, branch, file string) bool {
	entry, _, code := git(ctx, c.Folder, "--literal-pathspecs", "ls-tree", "-z", c.Result, "--", file)
	if code != 0 || !filepath.IsLocal(file) {
		return false
	}
	path := filepath.Join(c.Folder, file)
	info, err := os.Lstat(path)
	if entry == "" {
		if !errors.Is(err, os.ErrNotExist) {
			return false
		}
	} else {
		if err != nil || !info.Mode().IsRegular() {
			return false
		}
		mode := "100644"
		if info.Mode()&0100 != 0 {
			mode = "100755"
		}
		hash, _, code := git(ctx, c.Folder, "hash-object", "--no-filters", "--", file)
		if code != 0 || entry != mode+" blob "+strings.TrimSpace(hash)+"\t"+file+"\x00" {
			return false
		}
	}
	base, _, code := git(ctx, c.Folder, "--literal-pathspecs", "ls-tree", "-z", c.Base, "--", file)
	if code != 0 || !onBranch(ctx, git, c.Folder, branch, c.Base) {
		return false
	}
	if info != nil {
		root, err := os.OpenRoot(c.Folder)
		if err != nil {
			return false
		}
		defer root.Close()
		current, err := root.Lstat(file)
		if err != nil || !os.SameFile(info, current) || current.Size() != info.Size() || current.ModTime() != info.ModTime() || current.Mode() != info.Mode() {
			return false
		}
		if base == "" {
			return root.Remove(file) == nil
		}
	} else if _, err := os.Lstat(path); !errors.Is(err, os.ErrNotExist) {
		return false
	}
	if !strings.HasPrefix(base, "100644 blob ") && !strings.HasPrefix(base, "100755 blob ") {
		return false
	}
	_, _, code = git(ctx, c.Folder, "--literal-pathspecs", "restore", "--worktree", "--source="+c.Base, "--", file)
	return code == 0
}

// Merge joins the worker's branch into the user's branch and keeps the history
// of both. It returns the name of the user's branch. The source must still be the checked commit.
//
// The merged commit is made beside every folder first. Only when it is whole
// does the user's branch step forward to it, using the expected old tip.
// The optional recorder persists the intended update before the first write.
func Merge(ctx context.Context, git Git, put Put, top, branch, into, title, source string, checked func(base, result string) (string, error), recorders ...func(Checkout) error) (string, error) {
	record := func(c Checkout) error {
		for _, save := range recorders {
			if err := save(c); err != nil {
				return err
			}
		}
		return nil
	}
	into, err := Into(ctx, git, top, into)
	if err != nil {
		return "", err
	}
	theirs, err := Tip(ctx, git, top, branch)
	if err != nil {
		return "", err
	}
	if theirs == "" || theirs != source {
		return "", SourceChanged
	}
	ours, err := Tip(ctx, git, top, into)
	if err != nil {
		return "", err
	}
	if _, _, code := git(ctx, top, "merge-base", "--is-ancestor", theirs, ours); code == 0 {
		return into, nil
	} else if code != 1 {
		return "", errors.New("Git could not check whether this work is already merged.")
	}
	made, err := Combine(ctx, git, put, top, into, branch, title, ours, theirs)
	if err != nil {
		return "", err
	}
	// Check the exact commit before either delivery path can advance the target.
	if made, err = checked(ours, made); err != nil {
		return "", err
	}

	folder, err := openIn(ctx, git, top, into)
	if err != nil {
		return "", err
	}
	if folder == "" && rebased(ctx, git, top, into) {
		return "", fmt.Errorf("Nothing was merged, because your branch %s is in the middle of a rebase.", into)
	}
	if current, err := Tip(ctx, git, top, branch); err != nil || current != source {
		return "", SourceChanged
	}
	changed := errors.New("The destination changed. Check the open branch and its files before trying again.")
	if folder != "" {
		if !onBranch(ctx, git, folder, into, ours) {
			return "", changed
		}
		out, _, code := git(ctx, folder, "diff-tree", "-r", "-z", "--name-only", "--no-renames", ours, made)
		files, known := Own(ctx, git, folder, split(out))
		if code != 0 || !known {
			return "", errors.New("Git could not check the files in your folder.")
		}
		if len(files) > 0 {
			return "", &InTheWay{Folder: folder, Into: into, Tip: ours, Files: files}
		}
		// Update the checkout without moving HEAD. Only the named ref below
		// can advance, even if a different branch opens during the checkout.
		if err := record(Checkout{Folder: folder, Base: ours, Result: made}); err != nil {
			return "", err
		}
		if !onBranch(ctx, git, folder, into, ours) {
			return "", changed
		}
		if _, says, code := git(ctx, folder, "read-tree", "-m", "-u", ours, made); code != 0 {
			return "", refused(says)
		}
		if !onBranch(ctx, git, folder, into, ours) {
			return "", changed
		}
	} else if err := record(Checkout{}); err != nil {
		return "", err
	}
	if _, says, code := git(ctx, top, "update-ref", "-m", "merge "+branch, "refs/heads/"+into, made, ours); code != 0 {
		if folder != "" {
			if onBranch(ctx, git, folder, into, ours) {
				if _, _, back := git(ctx, folder, "read-tree", "-m", "-u", made, ours); back == 0 {
					return "", refused(says)
				}
			}
			return "", changed
		}
		return "", refused(says)
	}
	if now, err := Tip(ctx, git, top, into); err != nil || now != made {
		return "", Unverified
	}
	return into, nil
}

// Combine makes the proposed merge commit without moving either branch.
func Combine(ctx context.Context, git Git, put Put, top, into, branch, title, ours, theirs string) (string, error) {
	tree, conflict, says, code := together(ctx, git, put, top, ours, theirs)
	switch {
	case code == 1:
		return "", &Conflict{Into: into, Files: conflict}
	case code == 129:
		return "", errors.New("Nothing was merged, because the Git on this computer is too old; version 2.38 or newer is needed.")
	case code != 0:
		return "", refused(says)
	}
	made, says, code := git(ctx, top, "commit-tree", tree, "-p", ours, "-p", theirs, "-m", Title(branch, title))
	if code != 0 {
		return "", refused(says)
	}
	return strings.TrimSpace(made), nil
}

func onBranch(ctx context.Context, git Git, folder, branch, tip string) bool {
	ref, _, code := git(ctx, folder, "symbolic-ref", "--quiet", "HEAD")
	if code != 0 || strings.TrimSpace(ref) != "refs/heads/"+branch {
		return false
	}
	now, err := Tip(ctx, git, folder, branch)
	return err == nil && now == tip
}

// Into is the user's branch that work goes into: the one named, or else the one open now.
func Into(ctx context.Context, git Git, top, named string) (string, error) {
	if named != "" { // else no branch was open when the worker started
		return named, nil
	}
	open, _, code := git(ctx, top, "symbolic-ref", "--quiet", "--short", "HEAD")
	if code != 0 {
		return "", errors.New("Your folder is on no branch, so there is nothing to merge this work into.")
	}
	return strings.TrimSpace(open), nil
}

// Title is what the commit of a merge says.
func Title(branch, title string) string { return "Merge " + branch + ": " + title }

// Conflict is the error of Merge when both sides changed the same places.
type Conflict struct {
	Into  string
	Files []string
}

func display(files []string) string {
	return strings.Map(func(r rune) rune {
		if unicode.IsControl(r) {
			return '�'
		}
		return r
	}, strings.Join(files, ", "))
}
func (c *Conflict) Error() string {
	return fmt.Sprintf("Nothing was merged, because this work and your branch %s both changed the same places in %s.", c.Into, display(c.Files))
}

// InTheWay is the error of Merge when the user has changes in no commit in files that the
// work changes too.
type InTheWay struct {
	Folder string // where the branch Into is open
	Into   string
	Tip    string // its last commit
	Files  []string
}

func (w *InTheWay) Error() string {
	return fmt.Sprintf("Nothing was merged because there are uncommitted changes in %s. No worker can repair that. Check the changes and save them or put them aside before accepting this work.", display(w.Files))
}

// Has reports whether a commit is in the history of another one.
func Has(ctx context.Context, git Git, top, commit, in string) bool {
	_, _, code := git(ctx, top, "merge-base", "--is-ancestor", commit, in)
	return code == 0
}

// Parted is the last commit that two have in common, or empty.
func Parted(ctx context.Context, git Git, top, one, other string) string {
	out, _, code := git(ctx, top, "merge-base", one, other)
	if code != 0 {
		return ""
	}
	return strings.TrimSpace(out)
}

// Tip is the last commit of a branch.
func Tip(ctx context.Context, git Git, top, branch string) (string, error) {
	out, _, code := git(ctx, top, "rev-parse", "--verify", "--quiet", "refs/heads/"+branch+"^{commit}")
	if code != 0 {
		if strings.HasPrefix(branch, "marshal/") { // a worker's, whose name says nothing to the user
			return "", errors.New("The branch with this work is not there any more.")
		}
		return "", fmt.Errorf("The branch %s is not there any more.", branch)
	}
	return strings.TrimSpace(out), nil
}

func worktreeLines(out string) []string {
	if strings.Contains(out, "\x00") {
		return strings.Split(out, "\x00")
	}
	return strings.Split(out, "\n")
}

// openIn returns the folder in which a branch is open, or "".
func openIn(ctx context.Context, git Git, top, branch string) (string, error) {
	open, err := Open(ctx, git, top)
	return open[branch], err
}

// Open are the folders in which branches are open, by branch.
func Open(ctx context.Context, git Git, top string) (map[string]string, error) {
	out, _, code := git(ctx, top, "worktree", "list", "--porcelain", "-z")
	if code != 0 {
		return nil, errors.New("Git could not list the open work folders.")
	}
	folder, open := "", map[string]string{}
	for _, line := range worktreeLines(out) {
		if path, ok := strings.CutPrefix(line, "worktree "); ok {
			folder = path
		}
		if branch, ok := strings.CutPrefix(line, "branch refs/heads/"); ok && open[branch] == "" {
			if _, err := os.Stat(folder); err != nil {
				return nil, errors.New("Git listed a work folder that could not be checked.")
			}
			open[branch] = folder
		}
	}
	return open, nil
}

// rebased reports whether some folder is in the middle of a rebase of a branch.
// Git does not list the branch as open there, and moves it when the rebase ends.
func rebased(ctx context.Context, git Git, top, branch string) bool {
	out, _, _ := git(ctx, top, "worktree", "list", "--porcelain", "-z")
	for _, line := range worktreeLines(out) {
		folder, ok := strings.CutPrefix(line, "worktree ")
		if !ok {
			continue
		}
		for _, name := range []string{"rebase-merge/head-name", "rebase-apply/head-name"} {
			path, _, code := git(ctx, folder, "rev-parse", "--git-path", name)
			if code != 0 {
				continue
			}
			if path = strings.TrimSuffix(path, "\n"); !filepath.IsAbs(path) {
				path = filepath.Join(folder, path)
			}
			if data, err := os.ReadFile(path); err == nil && strings.TrimSpace(string(data)) == "refs/heads/"+branch {
				return true
			}
		}
	}
	return false
}

func refused(says string) error {
	if strings.HasPrefix(says, "Git could not find the filter program ") {
		return errors.New(says)
	}
	if strings.Contains(says, "No space left on device") {
		return errors.New("Git could not finish the merge because the disk is full.")
	}
	return errors.New("Git could not finish the merge. Check your branch and files before trying again.")
}

package changes

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"
)

// Git runs git in a folder: what it printed, what it complained about, and its
// exit code, or -1 when it did not run.
type Git func(ctx context.Context, dir string, args ...string) (out, says string, code int)

// mostFile is the size in bytes from which a file that git does not know is left
// out: it is hardly something to read, and git would copy it.
const mostFile = 5 << 20

// Now is the user's folder as it is, as a tree of git: with every changed and every
// new file, but without those that git ignores. Neither the folder nor the user's
// own list of files is touched. with gives a git with a list of its own, and temporary
// makes the folder for that list and says how to remove it.
func Now(ctx context.Context, git Git, with func(index string) Git, temporary func() (folder string, remove func(), err error), top string) (tree string, err error) {
	failed := errors.New("Git could not read what is in your folder.")
	folder, remove, err := temporary()
	if err != nil {
		return "", failed
	}
	defer remove()
	index := filepath.Join(folder, "index")
	// With a copy of the user's list git knows which files it need not read again.
	if path, _, code := git(ctx, top, "rev-parse", "--git-path", "index"); code == 0 {
		if path = strings.TrimSuffix(path, "\n"); !filepath.IsAbs(path) {
			path = filepath.Join(top, path)
		}
		info, missing := os.Stat(path)
		if data, err := os.ReadFile(path); missing == nil && err == nil && os.WriteFile(index, data, 0o600) == nil {
			// By the age of the list git knows which files may have changed in the second
			// in which it was written, and looks into those.
			if os.Chtimes(index, info.ModTime(), info.ModTime()) != nil {
				os.Remove(index)
			}
		}
	}
	own := with(index)
	if _, _, code := own(ctx, top, "add", "--update", "--", ":/"); code != 0 {
		return "", failed
	}
	out, _, code := own(ctx, top, "ls-files", "--others", "--exclude-standard", "-z")
	if code != 0 {
		return "", failed
	}
	var fresh []string
	for _, name := range strings.Split(strings.TrimSuffix(out, "\x00"), "\x00") {
		if info, err := os.Lstat(filepath.Join(top, name)); err == nil && !info.IsDir() && info.Size() <= mostFile {
			fresh = append(fresh, name)
		}
	}
	for len(fresh) > 0 {
		some := fresh[:min(len(fresh), 500)]
		fresh = fresh[len(some):]
		if _, _, code := own(ctx, top, append([]string{"update-index", "--add", "--"}, some...)...); code != 0 {
			return "", failed
		}
	}
	tree, _, code = own(ctx, top, "write-tree")
	if code != 0 { // in the middle of a merge with conflicts
		return "", errors.New("Your folder has a merge that is not finished, so its changes cannot be shown yet.")
	}
	return strings.TrimSpace(tree), nil
}

// Commit makes a commit of a tree on no branch, so that it can be opened in a folder.
func Commit(ctx context.Context, git Git, top, tree, parent string) (string, error) {
	out, _, code := git(ctx, top, "commit-tree", tree, "-p", parent, "-m", "Changes to look at")
	if code != 0 {
		return "", errors.New("Git could not put the changes together.")
	}
	return strings.TrimSpace(out), nil
}

// Tree is the tree of a commit, or empty.
func Tree(ctx context.Context, git Git, top, commit string) string {
	out, _, _ := git(ctx, top, "rev-parse", "--verify", "--quiet", commit+"^{tree}")
	return strings.TrimSpace(out)
}

// Known reports whether git still has something.
func Known(ctx context.Context, git Git, top, object string) bool {
	_, _, code := git(ctx, top, "cat-file", "-e", object+"^{tree}")
	return code == 0
}

// Main is the branch from which the open one went off, and the commit where; empty
// when there is no such branch, or it is the open one.
func Main(ctx context.Context, git Git, top, open string) (name, from string) {
	var names []string
	if out, _, code := git(ctx, top, "symbolic-ref", "--quiet", "--short", "refs/remotes/origin/HEAD"); code == 0 {
		remote := strings.TrimSpace(out)
		names = append(names, strings.TrimPrefix(remote, "origin/"), remote)
	}
	for _, name := range append(names, "main", "master", "trunk", "develop") {
		if name == open || strings.TrimPrefix(name, "origin/") == open {
			continue
		}
		if out, _, code := git(ctx, top, "merge-base", name, "HEAD"); code == 0 {
			return name, strings.TrimSpace(out)
		}
	}
	return "", ""
}

// One is a commit of the user's branch.
type One struct {
	ID, Title string
	At        time.Time
	Merge     bool // it joins two branches
}

// Recent are the last commits of what is open, the newest first, without those that
// leave says to leave out. It looks no further back than looked commits.
func Recent(ctx context.Context, git Git, top string, most, looked int, leave func(One) bool) []One {
	out, _, _ := git(ctx, top, "log", "-z", "--first-parent", "--max-count="+strconv.Itoa(looked), "--format=%H%x09%ct%x09%P%x09%s")
	var all []One
	for _, line := range strings.Split(strings.TrimSuffix(out, "\x00"), "\x00") {
		parts := strings.SplitN(line, "\t", 4)
		if len(parts) < 4 {
			continue
		}
		seconds, _ := strconv.ParseInt(parts[1], 10, 64)
		one := One{ID: parts[0], Title: parts[3], At: time.Unix(seconds, 0), Merge: strings.Contains(parts[2], " ")}
		if leave(one) {
			continue
		}
		if all = append(all, one); len(all) == most {
			break
		}
	}
	return all
}

// Before is what a commit started from: its first parent, or the empty tree.
func Before(ctx context.Context, git Git, top, commit string) (string, error) {
	if out, _, code := git(ctx, top, "rev-parse", "--verify", "--quiet", commit+"^1^{commit}"); code == 0 {
		return strings.TrimSpace(out), nil
	}
	out, _, code := git(ctx, top, "hash-object", "-t", "tree", os.DevNull)
	if code != 0 {
		return "", errors.New("Git could not find what this commit changed.")
	}
	return strings.TrimSpace(out), nil
}

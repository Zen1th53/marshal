package worktree

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"

	"github.com/Zen1th53/marshal/internal/hostgit"
	"github.com/Zen1th53/marshal/internal/model"
)

// Snapshot keeps the files of the worktree at path as one commit on base: what
// is committed there, staged, changed or new. Files that Git ignores are not in
// it. The worktree, its index and its branch stay as they are.
//
// last is the previous snapshot, or empty. It is returned again when nothing has
// changed since, and base when the files are those of base.
func (m *Manager) Snapshot(ctx context.Context, path, base, last string) (string, error) {
	if err := hostgit.RestoreRepository(m.repository, path); err != nil {
		return "", err
	}
	canonical, err := canonicalPath(path)
	if err != nil {
		return "", err
	}
	// The branch does not matter: the owner may have changed it.
	top, err := m.git(ctx, canonical, "rev-parse", "--show-toplevel")
	if err != nil {
		return "", err
	}
	if top, err = canonicalPath(top); err != nil {
		return "", err
	}
	if top != canonical || !pathWithin(m.root, canonical) {
		return "", fmt.Errorf("%w: path is not a worktree of a task", model.ErrConflict)
	}
	dir, err := os.MkdirTemp("", "marshal-snapshot-")
	if err != nil {
		return "", err
	}
	defer os.RemoveAll(dir)
	index := filepath.Join(dir, "index")
	git := func(args ...string) (string, error) {
		cmd, err := hostgit.Command(ctx, canonical, args...)
		if err != nil {
			return "", err
		}
		cmd.Env = append(cmd.Env, "GIT_INDEX_FILE="+index)
		var stderr bytes.Buffer
		cmd.Stderr = &stderr
		out, err := cmd.Output()
		if err != nil {
			return "", fmt.Errorf("git %s: %w: %s", args[0], err, bytes.TrimSpace(stderr.Bytes()))
		}
		return strings.TrimSpace(string(out)), nil
	}
	// A copy of the index also has the ignored files that were added on purpose.
	own, err := m.git(ctx, canonical, "rev-parse", "--git-path", "index")
	if err != nil {
		return "", err
	}
	if !filepath.IsAbs(own) {
		own = filepath.Join(canonical, own)
	}
	switch data, err := os.ReadFile(own); {
	case err == nil:
		if err := os.WriteFile(index, data, 0o600); err != nil {
			return "", err
		}
	case !errors.Is(err, fs.ErrNotExist):
		return "", err
	default:
		if _, err := git("read-tree", "HEAD"); err != nil {
			return "", err
		}
	}
	if _, err := git("add", "-A"); err != nil {
		return "", err
	}
	tree, err := git("write-tree")
	if err != nil {
		return "", err
	}
	return m.commitTree(ctx, canonical, tree, base, last)
}

// commitTree is the commit of tree on base, or the one of known, the first that
// has these files already.
func (m *Manager) commitTree(ctx context.Context, dir, tree, base string, known ...string) (string, error) {
	for _, commit := range append([]string{base}, known...) {
		if commit == "" {
			continue
		}
		has, err := m.git(ctx, dir, "rev-parse", "--verify", commit+"^{tree}")
		if err != nil {
			return "", err
		}
		if has == tree {
			return commit, nil
		}
	}
	return m.git(ctx, dir, "commit-tree", tree, "-p", base, "-m", "Marshal: work of a task that was taken over")
}

// ErrWorkConflicts says that two changes touch the same lines.
var ErrWorkConflicts = errors.New("the two changes conflict")

// Join adds the change between from and to to the snapshot onto, and returns the
// result as a commit on base.
func (m *Manager) Join(ctx context.Context, base, onto, from, to string) (string, error) {
	tree, err := m.git(ctx, m.repository, "merge-tree", "--write-tree", "--merge-base="+from, onto, to)
	if err != nil {
		if ctx.Err() == nil && strings.Contains(err.Error(), "exit status 1:") {
			return "", ErrWorkConflicts
		}
		return "", err
	}
	return m.commitTree(ctx, m.repository, tree, base, onto)
}

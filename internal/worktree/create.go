package worktree

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/Zen1th53/marshal/internal/hostgit"
	"github.com/Zen1th53/marshal/internal/model"
)

// stopGrace is how long a checkout that has begun may still run after a Stop.
// Only a test changes it.
var stopGrace = 2 * time.Minute

// targets admits one Prepare or Resume per worktree path at a time. A stopped
// one may still be finishing its checkout when Continue asks for the same path.
var targets sync.Map

func lockTarget(ctx context.Context, target string) (func(), error) {
	path, err := listed(target)
	if err != nil {
		return nil, err
	}
	slot, _ := targets.LoadOrStore(path, make(chan struct{}, 1))
	held := slot.(chan struct{})
	select {
	case held <- struct{}{}:
		return func() { <-held }, nil
	case <-ctx.Done():
		return nil, ctx.Err()
	}
}

// listed is the path Git lists for a worktree at target, which may not exist.
func listed(target string) (string, error) {
	root, err := canonicalPath(filepath.Dir(target))
	return filepath.Join(root, filepath.Base(target)), err
}

type registration struct {
	path, branch string
	locked       bool
}

func (m *Manager) registrations(ctx context.Context, repository string) ([]registration, error) {
	// Without -z, which Git has only since 2.36.
	out, err := m.git(ctx, repository, "worktree", "list", "--porcelain")
	if err != nil {
		return nil, err
	}
	var list []registration
	for _, field := range strings.Split(out, "\n") {
		key, value, _ := strings.Cut(field, " ")
		if key == "worktree" {
			list = append(list, registration{path: value})
		} else if len(list) > 0 && key == "branch" {
			list[len(list)-1].branch = value
		} else if len(list) > 0 && key == "locked" {
			list[len(list)-1].locked = true
		}
	}
	return list, nil
}

// create makes the task's worktree at an absent target. A branch that is
// already there is used only while no other worktree has it and it holds no
// commit of its own: one left behind an older base is moved to the base.
//
// Git makes the branch, the registration and the files one after the other,
// and cut off in between it leaves a part that blocks the task for good. A
// Stop therefore does not cut a creation that has begun.
func (m *Manager) create(ctx context.Context, repository, target string, request model.WorktreeRequest) error {
	ref := "refs/heads/" + request.Branch
	path, err := listed(target)
	if err != nil {
		return err
	}
	list, err := m.registrations(ctx, repository)
	if err != nil {
		return err
	}
	args := []string{"worktree", "add"}
	for _, r := range list {
		if r.path == path {
			// The registration of this very path has no folder any more.
			// Git asks for a second force when it is locked.
			args = append(args, "--force")
			if r.locked {
				args = append(args, "--force")
			}
		} else if r.branch == ref {
			return fmt.Errorf("%w: branch %s is checked out in another worktree: %s", model.ErrConflict, request.Branch, r.path)
		}
	}
	if _, err := m.git(ctx, repository, "show-ref", "--verify", "--quiet", ref); err == nil {
		head, err := m.git(ctx, repository, "rev-parse", "--verify", ref+"^{commit}")
		if err != nil {
			return err
		}
		if head == request.BaseCommit {
			args = append(args, target, request.Branch)
		} else if _, err := m.git(ctx, repository, "merge-base", "--is-ancestor", head, request.BaseCommit); err == nil {
			args = append(args, "-B", request.Branch, target, request.BaseCommit)
		} else {
			return fmt.Errorf("%w: branch %s already exists without its task worktree and holds commits that are not in the task's base commit; rename or merge that branch, then try again", model.ErrConflict, request.Branch)
		}
	} else {
		args = append(args, "-b", request.Branch, target, request.BaseCommit)
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	if err := hostgit.ForgetRepository(repository, target); err != nil {
		return err
	}
	whole, cancel := context.WithCancel(context.WithoutCancel(ctx))
	defer cancel()
	defer context.AfterFunc(ctx, func() {
		select {
		case <-time.After(stopGrace):
			cancel()
		case <-whole.Done():
		}
	})()
	if _, err := m.git(whole, repository, args...); err != nil {
		return fmt.Errorf("create task worktree: %w", err)
	}
	return hostgit.RecordRepository(repository, target)
}

// clearUnfinished frees a target whose creation was cut off (a crash, or a
// Stop in an older version). Such a folder was never given to a worker: the
// host records a worktree's identity first, and it has none. A complete and
// untouched worktree is removed; a partial checkout is moved aside, never
// deleted. Anything else stays, and the caller refuses it.
func (m *Manager) clearUnfinished(ctx context.Context, repository, target string, request model.WorktreeRequest) error {
	info, err := os.Lstat(target)
	if err != nil || !info.IsDir() {
		return nil
	}
	if recorded, err := hostgit.RepositoryRecorded(repository, target); err != nil || recorded {
		return err
	}
	path, err := listed(target)
	if err != nil {
		return err
	}
	list, err := m.registrations(ctx, repository)
	if err != nil {
		return err
	}
	var registered *registration
	for i := range list {
		if list[i].path == path {
			registered = &list[i]
		}
	}
	pointer := filepath.Join(target, ".git")
	link, err := os.Lstat(pointer)
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	if link != nil && (registered == nil || !link.Mode().IsRegular()) {
		return nil // someone else's repository
	}
	// Git holds a registration locked until its checkout is complete.
	if link != nil && !registered.locked {
		if registered.branch != "refs/heads/"+request.Branch {
			return nil
		}
		head, err := m.git(ctx, target, "rev-parse", "HEAD")
		if err != nil || head != request.BaseCommit {
			return nil
		}
		status, err := m.git(ctx, target, "status", "--porcelain=v1", "--untracked-files=all", "--ignored", "--ignore-submodules=none")
		if err != nil || status != "" {
			return nil
		}
		if _, err := m.git(ctx, repository, "worktree", "remove", target); err != nil {
			return fmt.Errorf("remove unused task worktree: %w", err)
		}
		return nil
	}
	if only, err := m.onlyBaseFiles(ctx, repository, target, request.BaseCommit); err != nil || !only {
		return err
	}
	if link != nil {
		// The pointer would name the registration of the new worktree.
		if err := os.Remove(pointer); err != nil {
			return err
		}
	}
	for n := 1; ; n++ {
		aside := fmt.Sprintf("%s%s%d", target, asideMark, n)
		if _, err := os.Lstat(aside); errors.Is(err, os.ErrNotExist) {
			return os.Rename(target, aside)
		} else if err != nil {
			return err
		}
	}
}

// asideMark names a partial checkout that was moved out of the way.
const asideMark = ".interrupted-"

// onlyBaseFiles reports whether every file below dir is a path of the commit.
func (m *Manager) onlyBaseFiles(ctx context.Context, repository, dir, commit string) (bool, error) {
	out, err := m.git(ctx, repository, "ls-tree", "-r", "-z", "--name-only", commit)
	if err != nil {
		return false, err
	}
	known := map[string]bool{".git": true}
	for _, name := range strings.Split(out, "\x00") {
		known[name] = true
	}
	only := true
	err = filepath.WalkDir(dir, func(path string, entry fs.DirEntry, err error) error {
		if err != nil || entry.IsDir() {
			return err
		}
		name, err := filepath.Rel(dir, path)
		if err == nil && !known[filepath.ToSlash(name)] {
			only = false
			return filepath.SkipAll
		}
		return err
	})
	return only, err
}

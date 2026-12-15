package driver

import (
	"bytes"
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"
)

type checkWorktreeKey struct{}

// WithCheckWorktree identifies the task's installed dependencies when the
// candidate is checked from the main repository (owner checks and merges).
func WithCheckWorktree(ctx context.Context, task string) context.Context {
	return context.WithValue(ctx, checkWorktreeKey{}, task)
}

var checkLocks = []string{"package-lock.json", "npm-shrinkwrap.json", "pnpm-lock.yaml", "yarn.lock", "bun.lockb", "composer.lock"}

func reuseCheckDependencies(ctx context.Context, checkout, wt string, clone func(context.Context, string, string) bool) string {
	args := []string{"ls-files", "-z", "--"}
	for _, name := range checkLocks {
		args = append(args, ":(glob)**/"+name)
	}
	files, err := git(ctx, checkout, args...)
	if err != nil || files == "" {
		return ""
	}
	task, explicit := ctx.Value(checkWorktreeKey{}).(string)
	main := wt
	if !explicit {
		task = wt
		// Git lists the main checkout first, even from a linked worktree.
		list, err := git(ctx, checkout, "worktree", "list", "--porcelain", "-z")
		if err != nil {
			return ""
		}
		first, _, _ := strings.Cut(list, "\x00")
		main = strings.TrimPrefix(first, "worktree ")
		if sameDirectory(task, main) {
			task = ""
		}
	}
	type source struct{ root, label string }
	sources := []source{{task, "the task's worktree"}, {main, "the main checkout"}}
	var log strings.Builder
	seen := make(map[string]bool)
	for lock := range strings.SplitSeq(files, "\x00") {
		if lock == "" || ctx.Err() != nil {
			break
		}
		folder := "node_modules"
		if filepath.Base(lock) == "composer.lock" {
			folder = "vendor"
		}
		rel := filepath.Join(filepath.Dir(lock), folder)
		dest := filepath.Join(checkout, rel)
		if seen[rel] {
			continue
		}
		if _, err := os.Lstat(dest); !os.IsNotExist(err) {
			continue
		}
		if _, err := git(ctx, checkout, "check-ignore", "-q", "--", rel+"/"); err != nil {
			continue
		}
		for _, src := range sources {
			if src.root == "" || !matchingDependencies(checkout, src.root, lock, rel) {
				continue
			}
			seen[rel] = true
			if clone(ctx, filepath.Join(src.root, rel), dest) {
				fmt.Fprintf(&log, "[marshal] reused %s from %s (same %s)\n", rel, src.label, filepath.Base(lock))
			} else {
				fmt.Fprintf(&log, "[marshal] could not reuse %s here (no copy-on-write); the check installs it itself\n", rel)
			}
			break
		}
	}
	return log.String()
}

func sameDirectory(a, b string) bool {
	x, err := os.Stat(a)
	y, err2 := os.Stat(b)
	return err == nil && err2 == nil && os.SameFile(x, y)
}

func matchingDependencies(checkout, root, lock, rel string) bool {
	// Reject symlinks in the source path, including a linked dependency folder.
	for p := rel; p != "."; p = filepath.Dir(p) {
		info, err := os.Lstat(filepath.Join(root, p))
		if err != nil || !info.IsDir() {
			return false
		}
	}
	a, b := filepath.Join(checkout, lock), filepath.Join(root, lock)
	for _, path := range []string{a, b} {
		info, err := os.Lstat(path)
		if err != nil || !info.Mode().IsRegular() {
			return false
		}
	}
	left, err := os.ReadFile(a)
	if err != nil {
		return false
	}
	right, err := os.ReadFile(b)
	return err == nil && bytes.Equal(left, right)
}

func cloneDependencies(ctx context.Context, src, dest string) bool {
	ctx, cancel := context.WithTimeout(ctx, 60*time.Second)
	defer cancel()
	args := dependencyCloneArgs(src, filepath.Dir(dest))
	if args == nil {
		return false
	}
	// Publish only a complete clone. A failed cp can leave a partial tree.
	stage, err := os.MkdirTemp(filepath.Dir(dest), "marshal-deps-")
	if err != nil {
		return false
	}
	defer os.RemoveAll(stage)
	tmp := filepath.Join(stage, "deps")
	return exec.CommandContext(ctx, "/bin/cp", append(args, src, tmp)...).Run() == nil && os.Rename(tmp, dest) == nil
}

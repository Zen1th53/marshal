package leftover

import (
	"context"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"time"
)

// Git runs git in a folder: what it printed, what it complained about, and its
// exit code, or -1 when it did not run.
type Git func(ctx context.Context, dir string, args ...string) (out, says string, code int)

// Size is how much a folder takes on the disk, in bytes, without following links.
func Size(ctx context.Context, folder string) (size int64) {
	_ = filepath.WalkDir(folder, func(_ string, d fs.DirEntry, err error) error {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if err == nil && d.Type().IsRegular() {
			if info, err := d.Info(); err == nil {
				size += info.Size()
			}
		}
		return nil // what cannot be read is not counted
	})
	return size
}

// There reports whether a folder is there.
func There(folder string) bool {
	info, err := os.Stat(folder)
	return folder != "" && err == nil && info.IsDir()
}

// Strays are folders that a reviewer or a test left in home when Marshal was cut
// off. known are the names that belong to a run here. Runs of another project in
// the same repository are not known here, so a folder counts only when it is on no
// branch, all of its commits are on some branch, and nobody has touched it for a day.
func Strays(ctx context.Context, git Git, top, home string, known func(name string) bool) (paths []string) {
	if real, err := filepath.EvalSymlinks(home); err == nil {
		home = real
	}
	out, _, _ := git(ctx, top, "worktree", "list", "--porcelain", "-z")
	for _, block := range strings.Split(out, "\x00\x00") {
		path, head, loose := "", "", false
		for _, line := range strings.Split(block, "\x00") {
			if p, ok := strings.CutPrefix(line, "worktree "); ok {
				path = filepath.FromSlash(p)
			} else if c, ok := strings.CutPrefix(line, "HEAD "); ok {
				head = c
			}
			loose = loose || line == "detached"
		}
		if !loose || head == "" || filepath.Dir(path) != home || known(filepath.Base(path)) {
			continue
		}
		if info, err := os.Stat(path); err != nil || time.Since(info.ModTime()) < 24*time.Hour {
			continue
		}
		if on, _, code := git(ctx, top, "for-each-ref", "--count=1", "--contains="+head, "--format=%(refname)", "refs/heads"); code == 0 && on != "" {
			paths = append(paths, path)
		}
	}
	return paths
}

// Branch takes a branch away when it is still at the given commit and open in no
// folder.
func Branch(ctx context.Context, git Git, top, branch, commit string) bool {
	if out, _, code := git(ctx, top, "for-each-ref", "--format=%(worktreepath)", "refs/heads/"+branch); code != 0 || len(out) > 1 {
		return false
	}
	_, _, code := git(ctx, top, "update-ref", "-d", "refs/heads/"+branch, commit)
	return code == 0
}

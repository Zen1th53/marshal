package leftover

import (
	"context"
	"io/fs"
	"os"
	"path/filepath"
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

// Strays are folders in home that belong to none of the known names and that nobody
// has touched for a day: left by a reviewer or a test when Marshal was cut off.
func Strays(home string, known func(name string) bool) (paths []string) {
	entries, _ := os.ReadDir(home)
	for _, e := range entries {
		if info, err := e.Info(); err == nil && e.IsDir() && !known(e.Name()) && time.Since(info.ModTime()) > 24*time.Hour {
			paths = append(paths, filepath.Join(home, e.Name()))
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

package execution

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"github.com/Zen1th53/marshal/internal/hostgit"
	"github.com/Zen1th53/marshal/internal/statepath"
)

type WorkspaceFileChanged struct{ Path string }

func (e *WorkspaceFileChanged) Error() string {
	return fmt.Sprintf("workspace file %q changed while it was being read", e.Path)
}

// WorkspaceTreeDigest binds verification to the bytes Process 05 actually
// leaves behind, including dirty and untracked files. Metadata owned by Git
// and MARSHAL is excluded, as are nested repositories and linked worktrees;
// symlinks are hashed as links and never followed.
func WorkspaceTreeDigest(root string) (string, error) {
	abs, err := filepath.Abs(root)
	if err != nil {
		return "", err
	}
	var paths []string
	err = filepath.WalkDir(abs, func(path string, entry os.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		rel, err := filepath.Rel(abs, path)
		if err != nil {
			return err
		}
		if rel == "." {
			return nil
		}
		first := strings.Split(filepath.ToSlash(rel), "/")[0]
		if first == ".git" || statepath.Reserved(first) {
			if entry.IsDir() {
				return filepath.SkipDir
			}
			return nil
		}
		// A nested repository or linked worktree (its own .git file or
		// directory) belongs to another checkout, not to this workspace.
		if entry.IsDir() {
			if _, err := os.Lstat(filepath.Join(path, ".git")); err == nil {
				return filepath.SkipDir
			}
			// Interpreter and tool caches are rebuilt by any run of the
			// project's own tests (a verifier running them writes
			// __pycache__); they are never part of a delivered result.
			if hostgit.DisposableCacheDir(entry.Name()) {
				return filepath.SkipDir
			}
		}
		paths = append(paths, rel)
		return nil
	})
	if err != nil {
		return "", err
	}
	sort.Strings(paths)
	workspace, err := os.OpenRoot(abs)
	if err != nil {
		return "", err
	}
	defer workspace.Close()
	h := sha256.New()
	for _, rel := range paths {
		path := filepath.Join(abs, rel)
		info, err := os.Lstat(path)
		if err != nil {
			return "", err
		}
		fmt.Fprintf(h, "%s\x00%s\x00", filepath.ToSlash(rel), info.Mode().String())
		if info.Mode()&os.ModeSymlink != 0 {
			target, err := os.Readlink(path)
			if err != nil {
				return "", err
			}
			io.WriteString(h, target)
		} else if info.Mode().IsRegular() {
			if err := hashWorkspaceFile(h, workspace, rel, info); err != nil {
				return "", err
			}
		}
		h.Write([]byte{0})
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}

func hashWorkspaceFile(tree io.Writer, workspace *os.Root, relative string, info os.FileInfo) error {
	// Opened through the workspace root, so a path can never leave the
	// workspace even if a directory is swapped for a link mid-walk.
	f, err := workspace.Open(relative)
	if err != nil {
		return err
	}
	defer f.Close()
	opened, err := f.Stat()
	if err != nil {
		return err
	}
	if !os.SameFile(info, opened) || info.Mode() != opened.Mode() {
		return &WorkspaceFileChanged{Path: relative}
	}
	content := sha256.New()
	size, err := io.Copy(io.MultiWriter(tree, content), f)
	if err != nil {
		return err
	}
	after, err := workspace.Lstat(relative)
	if err != nil {
		return err
	}
	if !os.SameFile(opened, after) || opened.Mode() != after.Mode() || size != after.Size() {
		return &WorkspaceFileChanged{Path: relative}
	}
	if opened.ModTime().Equal(after.ModTime()) && opened.Size() == after.Size() {
		return nil
	}
	// A touch during the read can leave the bytes intact. Compare another
	// read of the same file before accepting the bytes already hashed.
	if _, err := f.Seek(0, io.SeekStart); err != nil {
		return err
	}
	reread := sha256.New()
	n, err := io.CopyN(reread, f, size+1)
	if err != nil && err != io.EOF {
		return err
	}
	current, err := workspace.Lstat(relative)
	if err != nil {
		return err
	}
	if !os.SameFile(after, current) || after.Mode() != current.Mode() || n != size || current.Size() != size || !bytes.Equal(content.Sum(nil), reread.Sum(nil)) {
		return &WorkspaceFileChanged{Path: relative}
	}
	return nil
}

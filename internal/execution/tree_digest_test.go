package execution

import (
	"bytes"
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"testing"
	"time"

	"github.com/Zen1th53/marshal/internal/statepath"
)

type writeDuringDigest func([]byte) (int, error)

func (w writeDuringDigest) Write(p []byte) (int, error) { return w(p) }

func TestWorkspaceDigestTouchDuringRead(t *testing.T) {
	for _, tc := range []struct {
		name    string
		rewrite bool
	}{{"timestamp only", false}, {"different bytes", true}} {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			file := filepath.Join(dir, "project.txt")
			workspace, err := os.OpenRoot(dir)
			if err != nil {
				t.Fatal(err)
			}
			defer workspace.Close()
			original := []byte("first version")
			if err := os.WriteFile(file, original, 0600); err != nil {
				t.Fatal(err)
			}
			info, err := os.Stat(file)
			if err != nil {
				t.Fatal(err)
			}
			var read bytes.Buffer
			scan := workspaceFiles{ctx: t.Context(), root: workspace, limits: defaultWorkspaceLimits}
			err = scan.hashFile(writeDuringDigest(func(p []byte) (int, error) {
				if tc.rewrite {
					if err := os.WriteFile(file, []byte("other version"), 0600); err != nil {
						return 0, err
					}
				}
				stamp := info.ModTime().Add(2 * time.Second)
				if err := os.Chtimes(file, stamp, stamp); err != nil {
					return 0, err
				}
				return read.Write(p)
			}), "project.txt", info)
			if tc.rewrite {
				var changed *WorkspaceFileChanged
				if !errors.As(err, &changed) || changed.Path != "project.txt" {
					t.Fatalf("same-size rewrite during read accepted: %v", err)
				}
			} else if err != nil || !bytes.Equal(read.Bytes(), original) {
				t.Fatalf("timestamp-only update changed the snapshot: %q, %v", &read, err)
			}
		})
	}
}

func TestWorkspaceTreeDigestBindsDirtyFilesAndDoesNotFollowSymlinks(t *testing.T) {
	root := t.TempDir()
	if err := os.WriteFile(filepath.Join(root, "a"), []byte("one"), 0600); err != nil {
		t.Fatal(err)
	}
	first, err := WorkspaceTreeDigest(root)
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(root, "a")
	info, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte("two"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.Chtimes(path, info.ModTime(), info.ModTime()); err != nil {
		t.Fatal(err)
	}
	second, _ := WorkspaceTreeDigest(root)
	if first == second {
		t.Fatal("content mutation did not change tree")
	}
	outside := filepath.Join(t.TempDir(), "secret")
	os.WriteFile(outside, []byte("secret-one"), 0600)
	if err := os.Symlink(outside, filepath.Join(root, "link")); err != nil {
		t.Fatal(err)
	}
	linked, _ := WorkspaceTreeDigest(root)
	os.WriteFile(outside, []byte("secret-two"), 0600)
	after, _ := WorkspaceTreeDigest(root)
	if linked != after {
		t.Fatal("digest followed symlink outside workspace")
	}
}

func TestWorkspaceTreeDigestSkipsNestedRepositoriesAndWorktrees(t *testing.T) {
	root := t.TempDir()
	if err := os.WriteFile(filepath.Join(root, "a"), []byte("one"), 0600); err != nil {
		t.Fatal(err)
	}
	nested := filepath.Join(root, ".claude", "worktrees", "agent")
	if err := os.MkdirAll(nested, 0700); err != nil {
		t.Fatal(err)
	}
	// A linked worktree carries a .git file; a nested clone a .git directory.
	if err := os.WriteFile(filepath.Join(nested, ".git"), []byte("gitdir: elsewhere\n"), 0600); err != nil {
		t.Fatal(err)
	}
	before, err := WorkspaceTreeDigest(root)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(nested, "busy"), []byte("changing"), 0600); err != nil {
		t.Fatal(err)
	}
	after, err := WorkspaceTreeDigest(root)
	if err != nil || before != after {
		t.Fatalf("nested worktree changed the workspace digest: %v", err)
	}
	if err := os.WriteFile(filepath.Join(root, ".claude", "own"), []byte("x"), 0600); err != nil {
		t.Fatal(err)
	}
	if own, _ := WorkspaceTreeDigest(root); own == after {
		t.Fatal("a workspace file beside the nested worktree was ignored")
	}
}

func TestWorkspaceTreeDigestSkipsInterpreterCaches(t *testing.T) {
	root := t.TempDir()
	if err := os.WriteFile(filepath.Join(root, "calc.py"), []byte("def add(a, b):\n    return a + b\n"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(root, "pkg"), 0700); err != nil {
		t.Fatal(err)
	}
	before, err := WorkspaceTreeDigest(root)
	if err != nil {
		t.Fatal(err)
	}
	for _, dir := range []string{"__pycache__", "pkg/__pycache__", ".pytest_cache"} {
		if err := os.MkdirAll(filepath.Join(root, dir), 0700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(root, dir, "cache.pyc"), []byte("x"), 0600); err != nil {
			t.Fatal(err)
		}
	}
	after, err := WorkspaceTreeDigest(root)
	if err != nil || before == "" || after != before {
		t.Fatalf("a test run's caches changed the workspace digest: %v", err)
	}
	if err := os.WriteFile(filepath.Join(root, "pkg", "real.py"), []byte("x = 1\n"), 0600); err != nil {
		t.Fatal(err)
	}
	if real, _ := WorkspaceTreeDigest(root); real == after {
		t.Fatal("a source file beside a cache was ignored")
	}
}

func TestWorkspaceTreeDigestStopsAtCaps(t *testing.T) {
	root := t.TempDir()
	for i := range 4 {
		if err := os.WriteFile(filepath.Join(root, strconv.Itoa(i)), []byte("1234"), 0600); err != nil {
			t.Fatal(err)
		}
	}
	for _, limits := range []workspaceLimits{{entries: 3, bytes: 100}, {entries: 10, bytes: 15}} {
		digest, err := workspaceTreeDigest(t.Context(), root, limits)
		var limit *WorkspaceScanLimit
		if digest != "" || !errors.As(err, &limit) {
			t.Fatalf("limits %+v returned %q, %v", limits, digest, err)
		}
	}
}

func TestWorkspaceTreeDigestLargeSparseFileUsesMetadata(t *testing.T) {
	root := t.TempDir()
	path := filepath.Join(root, "archive.zip")
	size := int64(workspaceLargeFile + 1)
	makeSparse := func(path string) {
		t.Helper()
		f, err := os.Create(path)
		if err != nil {
			t.Fatal(err)
		}
		defer f.Close()
		if err := f.Truncate(size); err != nil {
			t.Fatal(err)
		}
	}
	makeSparse(path)
	info, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	digest := func() string {
		t.Helper()
		got, err := workspaceTreeDigest(t.Context(), root, workspaceLimits{entries: 2, bytes: 0})
		if err != nil {
			t.Fatal(err)
		}
		return got
	}
	before := digest()
	f, err := os.OpenFile(path, os.O_WRONLY, 0)
	if err != nil {
		t.Fatal(err)
	}
	_, err = f.WriteAt([]byte{42}, size-1)
	if closeErr := f.Close(); closeErr != nil || err != nil {
		t.Fatalf("write sparse file: %v, %v", err, closeErr)
	}
	if err := os.Chtimes(path, info.ModTime(), info.ModTime()); err != nil {
		t.Fatal(err)
	}
	if after := digest(); after != before {
		t.Fatal("large-file bytes changed the digest with metadata held constant")
	}
	stamp := info.ModTime().Add(2 * time.Second)
	if err := os.Chtimes(path, stamp, stamp); err != nil {
		t.Fatal(err)
	}
	touched := digest()
	if touched == before {
		t.Fatal("large-file timestamp was ignored")
	}
	replacement := filepath.Join(root, "replacement")
	makeSparse(replacement)
	if err := os.Chtimes(replacement, stamp, stamp); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(replacement, path); err != nil {
		t.Fatal(err)
	}
	if digest() == touched {
		t.Fatal("replacement inode was ignored")
	}
}

func TestWorkspaceFileReadCancelsBetweenChunks(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	root := t.TempDir()
	file := "source"
	data := bytes.Repeat([]byte{'a'}, 256<<10)
	if err := os.WriteFile(filepath.Join(root, file), data, 0600); err != nil {
		t.Fatal(err)
	}
	workspace, err := os.OpenRoot(root)
	if err != nil {
		t.Fatal(err)
	}
	defer workspace.Close()
	info, err := workspace.Lstat(file)
	if err != nil {
		t.Fatal(err)
	}
	scan := workspaceFiles{ctx: ctx, limits: defaultWorkspaceLimits, root: workspace}
	var n int
	err = scan.hashFile(writeDuringDigest(func(p []byte) (int, error) {
		n += len(p)
		cancel()
		return len(p), nil
	}), file, info)
	if !errors.Is(err, context.Canceled) || n == 0 || n >= len(data) {
		t.Fatalf("read %d of %d bytes, got %v", n, len(data), err)
	}
}

func TestWorkspaceTreeDigestUsesGitPaths(t *testing.T) {
	root := t.TempDir()
	git := func(args ...string) {
		t.Helper()
		cmd := exec.CommandContext(t.Context(), "git", args...)
		cmd.Dir = root
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v: %s", args, err, out)
		}
	}
	write := func(name, data string) {
		t.Helper()
		path := filepath.Join(root, name)
		if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(data), 0600); err != nil {
			t.Fatal(err)
		}
	}
	digest := func() string {
		t.Helper()
		got, err := WorkspaceTreeDigestContext(t.Context(), root)
		if err != nil {
			t.Fatal(err)
		}
		return got
	}
	git("init", "-q")
	write(".gitignore", "ignored/\n")
	write("ignored/tracked", "tracked")
	git("add", "-f", "ignored/tracked")
	first := digest()
	write("ignored/untracked", "ignored")
	write(statepath.Path(".", "cache"), "reserved")
	if digest() != first {
		t.Fatal("ignored or reserved files entered the digest")
	}
	write("ignored/tracked", "modified")
	second := digest()
	if second == first {
		t.Fatal("an ignored but tracked file was dropped")
	}
	write("untracked\nfile", "new source")
	third := digest()
	if third == second {
		t.Fatal("an untracked source file was dropped")
	}
	if err := os.Remove(filepath.Join(root, "ignored", "tracked")); err != nil {
		t.Fatal(err)
	}
	if fourth := digest(); fourth == third {
		t.Fatal("a tracked deletion did not change the digest")
	}
}

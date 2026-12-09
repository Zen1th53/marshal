package execution

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"
)

// largeGitTree writes files in nested directories under a fresh Git
// repository, with timestamps old enough to be reused from the cache.
func largeGitTree(t *testing.T, dirs, perDir int) (string, int) {
	t.Helper()
	root := t.TempDir()
	cmd := exec.CommandContext(t.Context(), "git", "init", "-q")
	cmd.Dir = root
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("git init: %v: %s", err, out)
	}
	old := time.Now().Add(-time.Hour)
	for d := range dirs {
		dir := filepath.Join(root, "pkg", fmt.Sprintf("a%02d", d%7), fmt.Sprintf("b%03d", d))
		if err := os.MkdirAll(dir, 0700); err != nil {
			t.Fatal(err)
		}
		for f := range perDir {
			path := filepath.Join(dir, fmt.Sprintf("f%03d.go", f))
			if err := os.WriteFile(path, []byte(fmt.Sprintf("package b%d\n// %d\n", d, f)), 0600); err != nil {
				t.Fatal(err)
			}
			if err := os.Chtimes(path, old, old); err != nil {
				t.Fatal(err)
			}
		}
	}
	return root, dirs * perDir
}

func countDigestReads(t *testing.T) *int {
	t.Helper()
	n := new(int)
	digestFileRead = func(string) { *n++ }
	// The tree was written moments ago; nanosecond timestamps make the
	// files safe to reuse at once.
	window := racyDigestWindow
	racyDigestWindow = 0
	t.Cleanup(func() { digestFileRead, racyDigestWindow = nil, window })
	return n
}

// A large repository used to time out because every file was resolved from
// the workspace root and every read started again from nothing.
func TestWorkspaceTreeDigestReusesUnchangedFiles(t *testing.T) {
	root, files := largeGitTree(t, 60, 20)
	reads := countDigestReads(t)
	first, err := WorkspaceTreeDigestContext(t.Context(), root)
	if err != nil {
		t.Fatal(err)
	}
	if *reads != files {
		t.Fatalf("first digest read %d files, want %d", *reads, files)
	}
	*reads = 0
	second, err := WorkspaceTreeDigestContext(t.Context(), root)
	if err != nil || second != first {
		t.Fatalf("unchanged tree digest %q != %q: %v", second, first, err)
	}
	if *reads != 0 {
		t.Fatalf("unchanged tree re-read %d files", *reads)
	}

	// Same size, restored modification time: only the change time moved.
	path := filepath.Join(root, "pkg", "a00", "b000", "f000.go")
	info, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	data[0] = 'P'
	if err := os.WriteFile(path, data, 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.Chtimes(path, info.ModTime(), info.ModTime()); err != nil {
		t.Fatal(err)
	}
	*reads = 0
	third, err := WorkspaceTreeDigestContext(t.Context(), root)
	if err != nil {
		t.Fatal(err)
	}
	if third == first || *reads != 1 {
		t.Fatalf("rewrite with restored mtime: digest changed %v, %d files read", third != first, *reads)
	}
}

func TestWorkspaceTreeDigestContinuesAfterInterruptedRead(t *testing.T) {
	root, files := largeGitTree(t, 30, 10)
	reads := countDigestReads(t)
	ctx, cancel := context.WithCancel(t.Context())
	digestFileRead = func(string) {
		if *reads++; *reads == files/2 {
			cancel()
		}
	}
	if _, err := WorkspaceTreeDigestContext(ctx, root); !errors.Is(err, context.Canceled) {
		t.Fatalf("interrupted digest: %v", err)
	}
	*reads = 0
	if _, err := WorkspaceTreeDigestContext(t.Context(), root); err != nil {
		t.Fatal(err)
	}
	if *reads != files-files/2 {
		t.Fatalf("retry read %d files, want the %d left", *reads, files-files/2)
	}
}

func TestWorkspaceScanOpensEachDirectoryOnce(t *testing.T) {
	root, _ := largeGitTree(t, 40, 5)
	var opens int
	err := withWorkspaceFiles(t.Context(), root, true, defaultWorkspaceLimits, func(s *workspaceFiles) error {
		opens = s.dirOpens
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	// pkg, 7 aNN directories and 40 bNNN directories.
	if want := 1 + 7 + 40; opens != want {
		t.Fatalf("scan opened %d directories, want %d", opens, want)
	}
}

func TestWorkspaceScanLimitAdvice(t *testing.T) {
	for _, limit := range []*WorkspaceScanLimit{{reason: "r", timeout: true}, {reason: "r"}} {
		if advice := limit.Advice(); advice == "" || filepath.Base(advice) == "Open Marshal in your project folder." {
			t.Fatalf("limit advice %q", advice)
		}
	}
}

// A read that needs longer than one time-limited pass (a new worktree on a
// loaded machine) no longer stops a final check: each pass keeps what it
// hashed and the next continues, so the digest completes and every file is
// read once.
func TestWorkspaceTreeDigestContinuesPastTheTimeLimit(t *testing.T) {
	root, files := largeGitTree(t, 10, 6)
	reads := countDigestReads(t)
	limit := workspaceScanTime
	workspaceScanTime = 150 * time.Millisecond
	t.Cleanup(func() { workspaceScanTime = limit })
	seen := map[string]int{}
	digestFileRead = func(rel string) {
		*reads++
		seen[rel]++
		time.Sleep(15 * time.Millisecond)
	}
	if _, err := WorkspaceTreeDigestContext(t.Context(), root); err != nil {
		t.Fatalf("a digest that advances stopped on the time limit: %v", err)
	}
	if *reads != files || len(seen) != files {
		t.Fatalf("read %d times over %d files, want each of %d once", *reads, len(seen), files)
	}
}

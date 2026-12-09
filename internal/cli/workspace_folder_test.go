package cli

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/Zen1th53/marshal/internal/execution"
	"github.com/Zen1th53/marshal/internal/tui"
)

func sparseFile(t *testing.T, path string, size int64) {
	t.Helper()
	file, err := os.Create(path)
	if err != nil {
		t.Fatal(err)
	}
	if err := file.Truncate(size); err != nil {
		file.Close()
		t.Fatal(err)
	}
	if err := file.Close(); err != nil {
		t.Fatal(err)
	}
}

// countWorkspaceScans counts the launch's size checks.
func countWorkspaceScans(t *testing.T) *int {
	t.Helper()
	scans := new(int)
	previous := checkWorkspaceSize
	checkWorkspaceSize = func(ctx context.Context, dir string, git bool) error {
		*scans++
		return previous(ctx, dir, git)
	}
	t.Cleanup(func() { checkWorkspaceSize = previous })
	return scans
}

// Marshal always opens: a huge folder that is not a Git project gets the
// Board with a notice, and its contents are never walked or hashed.
func TestControlCenterOpensBoardInHugeNonGitFolderWithoutScanning(t *testing.T) {
	scans := countWorkspaceScans(t)
	root := t.TempDir()
	sparseFile(t, filepath.Join(root, "archive.zip"), 64<<30)
	start := time.Now()
	_, stderr, code := runCLI(t, root, "tui")
	if elapsed := time.Since(start); elapsed > 5*time.Second {
		t.Fatalf("the launch took %s", elapsed)
	}
	if code != 0 || !strings.Contains(stderr, tui.NonGitFolderNotice) {
		t.Fatalf("code %d, stderr: %s", code, stderr)
	}
	if strings.Contains(stderr, "too large to scan") || strings.Contains(stderr, projectFolderHint) {
		t.Fatalf("the launch still refused: %s", stderr)
	}
	if *scans != 0 {
		t.Fatalf("the launch scanned the folder %d times", *scans)
	}
	entries, err := os.ReadDir(root)
	if err != nil || len(entries) != 1 {
		t.Fatalf("the launch created files: %v %v", entries, err)
	}
}

// A personal folder that is not a Git project gets the same Board: nothing
// is created there and nothing is asked.
func TestControlCenterPersonalNonGitFolderOpensBoard(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	root := filepath.Join(home, "Downloads")
	if err := os.Mkdir(root, 0700); err != nil {
		t.Fatal(err)
	}
	_, stderr, _ := runCLI(t, root, "tui")
	if !strings.Contains(stderr, tui.NonGitFolderNotice) {
		t.Fatalf("CLI notice: %s", stderr)
	}
	if _, err := os.Lstat(filepath.Join(root, ".git")); !os.IsNotExist(err) {
		t.Fatalf("the CLI started Git setup: %v", err)
	}
}

// In a Git project a size check that reaches a limit is a notice the Board
// shows, never a refusal.
func TestGitProjectScanLimitOpensWithNotice(t *testing.T) {
	big := t.TempDir()
	sparseFile(t, filepath.Join(big, "archive.zip"), 2<<30)
	limit := execution.CheckWorkspaceSize(context.Background(), big, false)
	if limit == nil {
		t.Fatal("the sparse folder did not reach the limit")
	}
	previous := checkWorkspaceSize
	checkWorkspaceSize = func(context.Context, string, bool) error { return limit }
	t.Cleanup(func() { checkWorkspaceSize = previous })

	repo := gitDirectory(t)
	var out, errBuf bytes.Buffer
	c := command{root: repo, stdin: strings.NewReader(""), stdout: &out, stderr: &errBuf}
	proceed, _, err := c.checkWorkspaceFolder(context.Background(), false)
	if err != nil || !proceed {
		t.Fatalf("proceed %v, err %v, stderr %s", proceed, err, errBuf.String())
	}
	for _, want := range []string{sizeCheckNotice, "too large to scan"} {
		if !strings.Contains(c.workspaceNotice, want) || !strings.Contains(errBuf.String(), want) {
			t.Fatalf("notice lacks %q: %q / %q", want, c.workspaceNotice, errBuf.String())
		}
	}
}

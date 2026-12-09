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

// Marshal always opens: a huge folder that is not a Git project gets the
// Board with a notice, and its contents are never walked or hashed.
func TestControlCenterOpensBoardInHugeNonGitFolderWithoutScanning(t *testing.T) {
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

// A Git project is not size-walked at launch: a folder over the size limit
// opens at once with no notice; the limit applies when a function needs the
// project files (the tree digest).
func TestGitProjectIsNotSizeWalkedAtLaunch(t *testing.T) {
	repo := gitDirectory(t)
	sparseFile(t, filepath.Join(repo, "archive.zip"), 2<<30)
	if execution.CheckWorkspaceSize(context.Background(), repo, false) == nil {
		t.Fatal("the sparse project did not reach the limit")
	}
	var out, errBuf bytes.Buffer
	c := command{root: repo, stdin: strings.NewReader(""), stdout: &out, stderr: &errBuf}
	proceed, _, err := c.checkWorkspaceFolder(context.Background(), false)
	if err != nil || !proceed {
		t.Fatalf("proceed %v, err %v, stderr %s", proceed, err, errBuf.String())
	}
	if c.workspaceNotice != "" || errBuf.Len() != 0 {
		t.Fatalf("the launch showed a notice: %q / %q", c.workspaceNotice, errBuf.String())
	}
}

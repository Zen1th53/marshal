package archtree

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"
	"testing"

	"github.com/Zen1th53/marshal/internal/archconform"
)

func write(t *testing.T, root, name, text string) {
	t.Helper()
	full := filepath.Join(root, filepath.FromSlash(name))
	if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(full, []byte(text), 0o644); err != nil {
		t.Fatal(err)
	}
}

func git(t *testing.T, dir string, args ...string) string {
	t.Helper()
	cmd := exec.Command("git", append([]string{"-C", dir, "-c", "user.name=t", "-c", "user.email=t@example.invalid", "-c", "commit.gpgSign=false"}, args...)...)
	cmd.Env = append(os.Environ(), "GIT_CONFIG_NOSYSTEM=1", "GIT_CONFIG_GLOBAL=/dev/null")
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("git %s: %v: %s", strings.Join(args, " "), err, out)
	}
	return strings.TrimSpace(string(out))
}

func modes(tree archconform.Tree) string {
	var out []string
	for _, e := range tree.Entries {
		out = append(out, e.Mode+" "+e.Path)
	}
	sort.Strings(out)
	return strings.Join(out, "\n")
}

// A commit and the working tree it was made from are listed with the same
// paths and modes, and read the same text: creating an architecture from
// disk and checking it from Git see one project.
func TestCommitAndWorkingTreeAgree(t *testing.T) {
	root := t.TempDir()
	git(t, root, "init", "-q")
	write(t, root, "main.go", "package main\n")
	write(t, root, "lib/x.py", "import os\n")
	write(t, root, "run.sh", "#!/bin/sh\n")
	write(t, root, ".gitignore", "/ignored/\n")
	write(t, root, "ignored/skip.go", "package skip\n")
	if err := os.Chmod(filepath.Join(root, "run.sh"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("../main.go", filepath.Join(root, "lib", "link.go")); err != nil {
		t.Fatal(err)
	}
	git(t, root, "add", "-A")
	git(t, root, "commit", "-q", "-m", "base")
	head := git(t, root, "rev-parse", "HEAD")
	ctx := context.Background()
	committed, err := Commit(ctx, root, head)
	if err != nil {
		t.Fatal(err)
	}
	working, err := WorkingTree(ctx, root)
	if err != nil {
		t.Fatal(err)
	}
	want := "100644 .gitignore\n100644 lib/x.py\n100644 main.go\n100755 run.sh\n120000 lib/link.go"
	if got := modes(committed); got != want {
		t.Fatalf("commit entries:\n%s", got)
	}
	if got := modes(working); got != want {
		t.Fatalf("working tree entries:\n%s", got)
	}
	for _, tree := range []archconform.Tree{committed, working} {
		texts, err := tree.Read([]string{"main.go", "lib/link.go", "absent.go"})
		if err != nil {
			t.Fatal(err)
		}
		if texts["main.go"] != "package main\n" || texts["lib/link.go"] != "../main.go" || len(texts) != 2 {
			t.Fatalf("texts = %q", texts)
		}
	}
	// An untracked file Git's ignores do not hide is part of the working
	// tree; a file deleted on disk is not.
	write(t, root, "new/n.go", "package n\n")
	if err := os.Remove(filepath.Join(root, "lib", "x.py")); err != nil {
		t.Fatal(err)
	}
	working, err = WorkingTree(ctx, root)
	if err != nil {
		t.Fatal(err)
	}
	if got := modes(working); !strings.Contains(got, "new/n.go") || strings.Contains(got, "lib/x.py") || strings.Contains(got, "ignored/") {
		t.Fatalf("working tree entries:\n%s", got)
	}
}

// A file over the byte limit is unread with the reason, never read as empty.
func TestLargeFileIsUnreadWithAReason(t *testing.T) {
	root := t.TempDir()
	git(t, root, "init", "-q")
	write(t, root, "big.go", "package big\n// "+strings.Repeat("x", ByteLimit)+"\n")
	write(t, root, "small.go", "package small\n")
	git(t, root, "add", "-A")
	git(t, root, "commit", "-q", "-m", "base")
	ctx := context.Background()
	committed, err := Commit(ctx, root, git(t, root, "rev-parse", "HEAD"))
	if err != nil {
		t.Fatal(err)
	}
	working, err := WorkingTree(ctx, root)
	if err != nil {
		t.Fatal(err)
	}
	for name, tree := range map[string]archconform.Tree{"commit": committed, "working tree": working} {
		texts, err := tree.Read([]string{"big.go", "small.go"})
		if err != nil {
			t.Fatal(err)
		}
		if _, read := texts["big.go"]; read || texts["small.go"] == "" {
			t.Fatalf("%s: texts = %d", name, len(texts))
		}
		if why := tree.Unread("big.go"); why != "larger than 512 KiB" {
			t.Fatalf("%s: reason = %q", name, why)
		}
		if why := tree.Unread("small.go"); why != "" {
			t.Fatalf("%s: a read file has a reason: %q", name, why)
		}
	}
}

// A directory that is not a Git repository is walked, without Git's own
// folder, installed packages or Marshal's state.
func TestWorkingTreeWithoutGit(t *testing.T) {
	root := t.TempDir()
	write(t, root, "main.go", "package main\n")
	write(t, root, "node_modules/m/i.js", "x")
	write(t, root, ".marshal/state.go", "x")
	write(t, root, "pkg/testdata/t.go", "package t\n")
	t.Setenv("GIT_CEILING_DIRECTORIES", filepath.Dir(root))
	tree, err := WorkingTree(context.Background(), root)
	if err != nil {
		t.Fatal(err)
	}
	if got := modes(tree); got != "100644 main.go\n100644 pkg/testdata/t.go" {
		t.Fatalf("entries:\n%s", got)
	}
}

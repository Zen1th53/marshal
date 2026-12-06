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

func digest(t *testing.T, tree archconform.Tree) string {
	t.Helper()
	snap, err := archconform.NewSnapshot(tree)
	if err != nil {
		t.Fatal(err)
	}
	return snap.Digest()
}

// The working tree's digest is the digest of its commit while nothing has
// changed, and changes with any content: an edit that keeps a file's size,
// an untracked file, a retargeted link, a deleted file. Marshal's own state
// folder never counts.
func TestWorkingTreeDigestFollowsContent(t *testing.T) {
	root := t.TempDir()
	git(t, root, "init", "-q")
	write(t, root, "main.go", "package main\n\nvar a = 1\n")
	write(t, root, "lib/x.py", "import os\n")
	if err := os.Symlink("x.py", filepath.Join(root, "lib", "link.py")); err != nil {
		t.Fatal(err)
	}
	git(t, root, "add", "-A")
	git(t, root, "commit", "-q", "-m", "base")
	ctx := context.Background()
	committed, err := Commit(ctx, root, git(t, root, "rev-parse", "HEAD"))
	if err != nil {
		t.Fatal(err)
	}
	read := func() string {
		t.Helper()
		tree, err := WorkingTree(ctx, root)
		if err != nil {
			t.Fatal(err)
		}
		for _, e := range tree.Entries {
			if e.Blob == "" {
				t.Fatalf("%s has no object ID", e.Path)
			}
		}
		return digest(t, tree)
	}
	clean := read()
	if want := digest(t, committed); clean != want {
		t.Fatalf("a clean working tree reads %s, its commit %s", clean, want)
	}
	seen := map[string]string{clean: "clean"}
	step := func(name string, change func()) {
		t.Helper()
		change()
		got := read()
		if earlier, dup := seen[got]; dup {
			t.Fatalf("%s: the digest is the one of %q", name, earlier)
		}
		seen[got] = name
	}
	write(t, root, ".marshal/state.json", "{}")
	if read() != clean {
		t.Fatal("Marshal's state folder changed the digest")
	}
	step("same-size edit", func() { write(t, root, "main.go", "package main\n\nvar a = 2\n") })
	step("untracked file", func() { write(t, root, "new.ts", "export {}\n") })
	step("untracked file edited", func() { write(t, root, "new.ts", "export  {}\n") })
	step("link retargeted", func() {
		if err := os.Remove(filepath.Join(root, "lib", "link.py")); err != nil {
			t.Fatal(err)
		}
		if err := os.Symlink("../main.go", filepath.Join(root, "lib", "link.py")); err != nil {
			t.Fatal(err)
		}
	})
	step("file deleted", func() {
		if err := os.Remove(filepath.Join(root, "lib", "x.py")); err != nil {
			t.Fatal(err)
		}
	})
	// Putting everything back gives the first digest again.
	git(t, root, "checkout", "-q", "--", ".")
	if err := os.Remove(filepath.Join(root, "new.ts")); err != nil {
		t.Fatal(err)
	}
	if got := read(); got != clean {
		t.Fatalf("restored tree reads %s, want %s", got, clean)
	}
}

// A directory that is not a Git repository still gets a content digest.
func TestWorkingTreeDigestWithoutGit(t *testing.T) {
	root := t.TempDir()
	write(t, root, "a.py", "import b\n")
	write(t, root, "b.py", "x = 1\n")
	ctx := context.Background()
	first, err := WorkingTree(ctx, root)
	if err != nil {
		t.Fatal(err)
	}
	write(t, root, "b.py", "x = 2\n")
	second, err := WorkingTree(ctx, root)
	if err != nil {
		t.Fatal(err)
	}
	if digest(t, first) == digest(t, second) {
		t.Fatal("an edit did not change the digest")
	}
	// The same bytes hash as Git hashes a blob.
	want := git(t, root, "hash-object", "--no-filters", "a.py")
	for _, e := range first.Entries {
		if e.Path == "a.py" && e.Blob != want {
			t.Fatalf("blob id = %q, git says %q", e.Blob, want)
		}
	}
}

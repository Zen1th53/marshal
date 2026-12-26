//go:build external

package work

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestPrepare(t *testing.T) {
	b, ctx := newBench(t), context.Background()
	open := func(name string) string {
		b.needs.Folder = filepath.Join(filepath.Dir(b.repo), name)
		b.repo = b.needs.Folder
		os.MkdirAll(b.repo, 0o700)
		return b.repo
	}
	offer := func() *Preparation { return b.Functions(ctx)[1].Prepare }

	if offer() != nil {
		t.Error("offered for a folder that is ready")
	}
	folder := open("plain")
	put(t, folder, "a.txt", "one\n")
	put(t, folder, "secret.txt", "s\n")
	put(t, folder, ".gitignore", "secret.txt\n")
	o := offer()
	if o == nil || !strings.Contains(o.Button, "Git repository") || !strings.Contains(o.Does, folder) {
		t.Fatalf("%+v", o)
	}
	if err := b.Prepare(ctx); err != nil {
		t.Fatal(err)
	}
	if files := b.git("ls-tree", "-r", "--name-only", "HEAD"); files != ".gitignore\na.txt" {
		t.Errorf("committed %q", files)
	}
	if err := b.Prepare(ctx); err != nil || b.git("rev-list", "--count", "HEAD") != "1" {
		t.Errorf("a second click: %v", err)
	}
	if f := b.Functions(ctx)[1]; !f.Ready || f.Prepare != nil {
		t.Errorf("%+v", f)
	}
	if run := b.build("Say hello"); run.State != RunFinished {
		t.Errorf("%+v", run)
	}

	// An empty folder, and a repository that has no commit yet.
	for _, name := range []string{"empty", "begun"} {
		open(name)
		if name == "begun" {
			b.git("init", "-q")
		}
		if err := b.Prepare(ctx); err != nil || !b.Functions(ctx)[1].Ready {
			t.Errorf("%s: %v", name, err)
		}
	}

	// Another repository inside would reach no worker.
	folder = open("outer")
	inner := open("outer/inner")
	b.git("init", "-q")
	b.git("commit", "-q", "--allow-empty", "-m", "first")
	b.needs.Folder, b.repo = folder, folder
	if err := b.Prepare(ctx); err == nil || !strings.Contains(err.Error(), filepath.Base(inner)) {
		t.Errorf("%v", err)
	}
	if b.git("rev-list", "--all") != "" {
		t.Error("something was committed")
	}

	// Neither the home folder nor a broken repository.
	b.needs.Folder = os.Getenv("HOME")
	if offer() != nil || b.Prepare(ctx) == nil {
		t.Error("offered for the home folder")
	}
	put(t, open("broken"), ".git", "gitdir: /nowhere\n")
	if offer() != nil || b.Prepare(ctx) == nil {
		t.Error("offered for a broken repository")
	}
}

func TestCommitTreeFiles(t *testing.T) {
	b := newBench(t)
	b.repo = t.TempDir()
	b.needs.Folder = b.repo
	put(t, b.repo, "node.json", "initial")
	put(t, b.repo, "notes", "unrelated")
	if err := b.CommitTree(t.Context(), []string{"node.json"}, nil); err != nil {
		t.Fatal(err)
	}
	if got := b.git("ls-tree", "-r", "--name-only", "HEAD"); got != "node.json" {
		t.Fatal(got)
	}
	b.git("add", "notes")
	put(t, b.repo, "node.json", "grown")
	put(t, b.repo, "orders", "new")
	if err := b.CommitTree(t.Context(), []string{"orders"}, []string{"node.json"}); err != nil {
		t.Fatal(err)
	}
	if got := b.git("diff", "--name-only", "HEAD^", "HEAD"); got != "node.json\norders" {
		t.Fatal(got)
	}
	if got := b.git("diff", "--cached", "--name-only"); got != "notes" {
		t.Fatal(got)
	}
}

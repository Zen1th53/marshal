//go:build external && !windows

package work

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Zen1th53/marshal/internal/work/connect"
	"github.com/Zen1th53/marshal/internal/work/deliver"
	"github.com/Zen1th53/marshal/internal/work/git"
)

func TestRepositoryFilters(t *testing.T) {
	for _, kind := range []string{"pair", "process"} {
		t.Run(kind, func(t *testing.T) {
			ctx := t.Context()
			b := newBench(t)
			put(t, b.repo, ".gitattributes", "a.txt filter=case\n")
			b.git("config", "filter.case.required", "true")
			if kind == "process" {
				path, err := filepath.Abs("git/testdata/filter.py")
				if err != nil {
					t.Fatal(err)
				}
				t.Setenv("TEST_FILTER", path)
				b.git("config", "filter.case.process", `python3 "$TEST_FILTER"`)
			} else {
				b.git("config", "filter.case.clean", "tr a-z A-Z")
				b.git("config", "filter.case.smudge", "tr A-Z a-z")
			}
			put(t, b.repo, "a.txt", "second\n")
			if err := b.CommitTree(ctx, []string{".gitattributes"}, []string{"a.txt"}); err != nil {
				t.Fatal(err)
			}
			if got := b.git("show", "HEAD:a.txt"); got != "SECOND" {
				t.Errorf("commit stored %q", got)
			}

			// Seed a canonical blob independently of add. Otherwise two skipped
			// conversions could produce the expected checkout by accident.
			blob, says, code := git.Fed("SECOND\n")(ctx, b.repo, "hash-object", "-w", "--stdin")
			if code != 0 {
				t.Fatal(says)
			}
			b.git("update-index", "--cacheinfo", "100644,"+strings.TrimSpace(blob)+",a.txt")
			b.git("commit", "--allow-empty", "-qm", "canonical")
			place, err := b.workers.Look(ctx, b.repo)
			if err != nil {
				t.Fatal(err)
			}
			worker, err := b.workers.Start(ctx, place, b.workers.Plan(ctx, place, "1", "test"))
			if err != nil {
				t.Fatal(err)
			}
			if data, err := os.ReadFile(filepath.Join(worker.Path, "a.txt")); err != nil || string(data) != "second\n" {
				t.Errorf("worker read %q, %v", data, err)
			}
			if got := b.git("status", "--porcelain"); got != "" {
				t.Errorf("status %q", got)
			}
			if got := b.git("diff", "HEAD", "--"); got != "" {
				t.Errorf("diff %q", got)
			}

			put(t, b.repo, "a.txt", "third\n")
			if err := b.Mark(ctx, "before"); err != nil {
				t.Fatal(err)
			}
			tree, _, ok := b.marked(ctx, b.repo, "before")
			if !ok || b.git("show", tree+":a.txt") != "THIRD" {
				t.Error("snapshot did not clean a.txt")
			}
			if got := b.git("show", ":a.txt"); got != "SECOND" {
				t.Errorf("snapshot changed index to %q", got)
			}
		})
	}
}

func TestMissingFilter(t *testing.T) {
	ctx := t.Context()
	b := newBench(t)
	put(t, b.repo, ".gitattributes", "a.txt filter=case\n")
	b.git("add", ".gitattributes")
	b.git("commit", "-qm", "attributes")
	const missing = "marshal-missing-filter-program"
	b.git("config", "filter.case.required", "true")
	b.git("config", "filter.case.process", missing+" filter-process")
	place, err := b.workers.Look(ctx, b.repo)
	if err != nil {
		t.Fatal(err)
	}
	check := func(operation string, err error) {
		t.Helper()
		if err == nil || !strings.Contains(err.Error(), missing) {
			t.Errorf("%s: %v", operation, err)
		}
	}
	_, err = b.workers.Start(ctx, place, b.workers.Plan(ctx, place, "1", "test"))
	check("worker", err)
	put(t, b.repo, "a.txt", "changed\n")
	check("snapshot", b.Mark(ctx, "before"))
	check("commit", b.CommitTree(ctx, nil, []string{"a.txt"}))
	b.git("config", "--unset", "filter.case.process")
	b.git("config", "filter.case.clean", missing)
	_, err = b.Changes(ctx, Source{Kind: "folder"})
	check("changes", err)
	files := ownFiles(&deliver.InTheWay{Folder: b.repo, Tip: place.Base, Files: []string{"a.txt"}})
	_, err = files.Keep(ctx, "backup")
	check("backup", err)
	_, _, err = connect.Save(ctx, git.Run, b.repo, "", place.Base, nil)
	check("connection", err)
}

func TestMissingSmudgeOnDelivery(t *testing.T) {
	b := newBench(t)
	b.git("checkout", "-qb", "topic")
	put(t, b.repo, ".gitattributes", "new.txt filter=case\n")
	put(t, b.repo, "new.txt", "stored\n")
	b.git("add", "-A")
	b.git("commit", "-qm", "new file")
	tip := b.git("rev-parse", "HEAD")
	b.git("checkout", "-q", "trunk")
	b.git("config", "filter.case.required", "true")
	b.git("config", "filter.case.smudge", "marshal-missing-smudge")
	_, err := deliver.Merge(t.Context(), git.Run, putFiles, b.repo, "topic", "trunk", "new file", tip, func(_, result string) (string, error) { return result, nil })
	if err == nil || !strings.Contains(err.Error(), "marshal-missing-smudge") {
		t.Fatalf("delivery: %v", err)
	}
}

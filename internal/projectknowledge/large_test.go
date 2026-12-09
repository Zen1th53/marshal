package projectknowledge

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"testing"
	"time"

	"github.com/Zen1th53/marshal/internal/statepath"
)

// largeFixture is a repository of many small Go files, each naming the same
// identifiers many times, as generated and vendored code does.
func largeFixture(t *testing.T, files int) (string, *Index) {
	t.Helper()
	root := t.TempDir()
	git(t, root, "init", "-b", "main")
	git(t, root, "config", "user.name", "Fixture")
	git(t, root, "config", "user.email", "fixture@example.invalid")
	write(t, root, "go.mod", "module example.invalid/large\n\ngo 1.25\n")
	for n := range files {
		write(t, root, fmt.Sprintf("pkg/p%02d/f%03d.go", n%9, n), fmt.Sprintf("package p%02d\n\nfunc F%d(err error) error {\n\tif err != nil {\n\t\treturn err\n\t}\n\tif err != nil {\n\t\treturn err\n\t}\n\treturn nil\n}\n", n%9, n))
	}
	git(t, root, "add", ".")
	git(t, root, "commit", "-m", "fixture")
	idx, err := Open(root, filepath.Join(root, statepath.DirName))
	if err != nil {
		t.Fatal(err)
	}
	return root, idx
}

// Every occurrence of a name used to be its own row: the Kubernetes index
// grew past 1 GB, 95% of it rows for err, nil and the like.
func TestKnowledgeKeepsOneReferencePerNameAndFile(t *testing.T) {
	_, idx := largeFixture(t, 3)
	s, err := idx.Refresh(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	// Per file: err and nil once each (the parameter type error too).
	if s.Stats.References != 3*3 {
		t.Fatalf("indexed %d references for 3 files, want 9", s.Stats.References)
	}
	if got := query(t, idx, "references", "err", "").Items; len(got) != 3 {
		t.Fatalf("references to err: %d rows, want one per file", len(got))
	}
}

// A refresh interrupted part way (a restart) keeps the batches it committed;
// the next refresh reuses them instead of indexing everything again.
func TestKnowledgeRefreshResumesAfterInterruption(t *testing.T) {
	_, idx := largeFixture(t, 40)
	batch := refreshBatch
	refreshBatch = 5
	t.Cleanup(func() { refreshBatch = batch })
	ctx, cancel := context.WithCancel(t.Context())
	progress := WithProgress(ctx, func(p Progress) {
		if p.Phase == "index" && p.Done >= 25 {
			cancel()
		}
	})
	if _, err := idx.Refresh(progress); !errors.Is(err, context.Canceled) {
		t.Fatalf("interrupted refresh: %v", err)
	}
	s, err := idx.Refresh(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	if s.Stats.Reused < 20 || s.Stats.Changed+s.Stats.Reused != s.Stats.Files {
		t.Fatalf("resumed refresh reused %d and changed %d of %d files", s.Stats.Reused, s.Stats.Changed, s.Stats.Files)
	}
}

// A query used to take the index lock a refresh holds for its whole build,
// so every MCP knowledge call waited minutes on a large repository.
func TestKnowledgeQueryDoesNotWaitForRefresh(t *testing.T) {
	_, idx := largeFixture(t, 4)
	if _, err := idx.Refresh(t.Context()); err != nil {
		t.Fatal(err)
	}
	unlock := idx.lock() // as a refresh in progress holds it
	defer unlock()
	done := make(chan error, 1)
	go func() {
		_, err := idx.Query(t.Context(), Query{Mode: "overview", Limit: 5})
		done <- err
	}()
	select {
	case err := <-done:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("query waited for the refresh lock")
	}
}

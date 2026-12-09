package app

import (
	"os"
	"path/filepath"
	"testing"
)

// TestDeferredOpenBuildsKnowledgeIndexOnlyOnDemand guards the lazy start: a
// runtime opened with DeferKnowledgeIndex reads, hashes and indexes nothing;
// the first function that needs the index builds it exactly once.
func TestDeferredOpenBuildsKnowledgeIndexOnlyOnDemand(t *testing.T) {
	repo := runtimeRepo(t)
	root := repo.Path()
	before := KnowledgeIndexBuilds()
	layout, err := BootstrapWithOptions(t.Context(), root, BootstrapOptions{DeferKnowledgeIndex: true})
	if err != nil {
		t.Fatal(err)
	}
	rt, err := OpenWithOptions(t.Context(), root, Options{DeferKnowledgeIndex: true})
	if err != nil {
		t.Fatal(err)
	}
	defer rt.Close()

	if got := KnowledgeIndexBuilds(); got != before {
		t.Fatalf("opening a deferred runtime started %d knowledge index build(s); want none", got-before)
	}
	if st := rt.KnowledgeIndexStatus(); !st.Pending || st.Indexing || st.Done {
		t.Fatalf("status after open = %+v, want pending and not running", st)
	}
	if _, err := os.Stat(filepath.Join(layout.RuntimeDir, "knowledge", "index-v1.db")); !os.IsNotExist(err) {
		t.Fatalf("deferred open wrote the knowledge index: %v", err)
	}

	if err := rt.WaitKnowledgeIndex(t.Context()); err != nil {
		t.Fatal(err)
	}
	if got := KnowledgeIndexBuilds(); got != before+1 {
		t.Fatalf("WaitKnowledgeIndex started %d build(s), want exactly 1", got-before)
	}
	if st := rt.KnowledgeIndexStatus(); !st.Done || st.Err != nil {
		t.Fatalf("status after WaitKnowledgeIndex = %+v, want done", st)
	}

	if err := rt.WaitKnowledgeIndex(t.Context()); err != nil {
		t.Fatal(err)
	}
	if got := KnowledgeIndexBuilds(); got != before+1 {
		t.Fatalf("a second WaitKnowledgeIndex built the index again (%d builds, want 1)", got-before)
	}
}

package app

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/Zen1th53/marshal/internal/authz"
	"github.com/Zen1th53/marshal/internal/project"
	"github.com/Zen1th53/marshal/internal/projectknowledge"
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

// TestFirstQueryOnUnbuiltIndexStartsBuildAndSaysIndexing guards against a
// query answering as if the project had nothing: the very first knowledge
// query or project-context read on a deferred runtime starts the build and
// answers that the project is indexing, with progress, until it is done.
func TestFirstQueryOnUnbuiltIndexStartsBuildAndSaysIndexing(t *testing.T) {
	principal := authz.Principal{ID: "test-dev", Role: authz.Role{Name: "developer", Authorities: []authz.Authority{authz.AuthorityTaskPlan, authz.AuthoritySourceWrite}}}
	queries := map[string]func(rt *Runtime) error{
		"ProjectKnowledge": func(rt *Runtime) error {
			_, err := rt.ProjectKnowledge(t.Context(), principal, rt.ProjectID(), "", false, projectknowledge.Query{Mode: "overview", Limit: 5})
			return err
		},
		"ProjectContext": func(rt *Runtime) error {
			_, err := rt.ProjectContext(t.Context(), principal, rt.ProjectID(), "", false, "")
			return err
		},
		"MarshalProjectContext": func(rt *Runtime) error {
			_, err := rt.MarshalProjectContext(t.Context(), rt.layout.Root, "")
			return err
		},
	}
	for name, query := range queries {
		t.Run(name, func(t *testing.T) {
			repo := runtimeRepo(t)
			if _, err := BootstrapWithOptions(t.Context(), repo.Path(), BootstrapOptions{DeferKnowledgeIndex: true}); err != nil {
				t.Fatal(err)
			}
			rt, err := OpenWithOptions(t.Context(), repo.Path(), Options{DeferKnowledgeIndex: true})
			if err != nil {
				t.Fatal(err)
			}
			defer rt.Close()
			started := make(chan struct{})
			release := make(chan struct{})
			rt.knowledge.ensureFn = func(ctx context.Context, l project.Layout, prev ...string) error {
				close(started)
				select {
				case <-release:
				case <-ctx.Done():
					return ctx.Err()
				}
				return ensureProjectKnowledge(ctx, l, prev...)
			}
			if st := rt.KnowledgeIndexStatus(); st.Indexing {
				t.Fatalf("status before any query = %+v, want not running", st)
			}
			err = query(rt)
			if !errors.Is(err, ErrKnowledgeIndexing) {
				t.Fatalf("first %s = %v, want ErrKnowledgeIndexing", name, err)
			}
			<-started
			if st := rt.KnowledgeIndexStatus(); !st.Indexing {
				t.Fatalf("status after the first query = %+v, want a build running", st)
			}
			close(release)
			if err := rt.WaitKnowledgeIndex(t.Context()); err != nil {
				t.Fatal(err)
			}
			if err := query(rt); errors.Is(err, ErrKnowledgeIndexing) {
				t.Fatalf("%s after the index is built still says indexing: %v", name, err)
			}
		})
	}
}

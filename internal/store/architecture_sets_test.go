package store

import (
	"encoding/json"
	"sync"
	"testing"

	aw "github.com/Zen1th53/marshal/internal/architectureworkspace"
	"github.com/Zen1th53/marshal/internal/projectcontext"
)

func TestArchitectureSetCASAndHistoricalStability(t *testing.T) {
	ctx := t.Context()
	st, err := Open(ctx, t.TempDir()+"/state.db")
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	if err = st.Migrate(ctx); err != nil {
		t.Fatal(err)
	}
	c := projectcontext.Contract{FormatVersion: 1, Revision: 1, Project: projectcontext.ProjectBinding{CanonicalID: "project", StorageID: "project"}, ID: "system", Purpose: "Serve", Invariants: []string{"preserve"}, Components: []projectcontext.Component{{ID: "api", Responsibility: "serve", Paths: []string{"src"}}}}
	var r aw.Records
	r.Seed(c)
	view, _ := aw.Project(c, nil)
	s, err := aw.NewLegacySet(c, r, view, aw.Baseline{Commit: "abc"})
	if err != nil {
		t.Fatal(err)
	}
	if err = st.AppendArchitectureSet(ctx, "p", s); err != nil {
		t.Fatal(err)
	}
	before, _ := json.Marshal(s)
	parent := s.Ref()
	s.Parent = &parent
	s.Revision = 2
	s.Baseline.Commit = "def"
	if err = s.Seal(); err != nil {
		t.Fatal(err)
	}
	results := make(chan error, 2)
	var wg sync.WaitGroup
	for range 2 {
		wg.Add(1)
		go func() { defer wg.Done(); results <- st.AppendArchitectureSet(ctx, "p", s) }()
	}
	wg.Wait()
	close(results)
	success := 0
	for err := range results {
		if err == nil {
			success++
		}
	}
	if success != 1 {
		t.Fatalf("CAS successes %d", success)
	}
	old, err := st.ReadArchitectureSet(ctx, "p", "NOW", 1)
	if err != nil {
		t.Fatal(err)
	}
	after, _ := json.Marshal(old)
	if string(before) != string(after) {
		t.Fatal("history changed")
	}
	history, err := st.ArchitectureSetHistory(ctx, "p")
	if err != nil || len(history) != 2 {
		t.Fatalf("history %v %v", history, err)
	}
	target := s
	target.Kind = "THEN"
	target.Revision = 1
	target.Parent = nil
	now := s.Ref()
	target.Now = &now
	target.Seal()
	if err = st.AppendArchitectureSet(ctx, "p", target); err != nil {
		t.Fatal(err)
	}
	target.Revision = 2
	ref := target.Ref()
	ref.Revision = 1
	target.Parent = &ref
	target.Now.Digest = "wrong"
	target.Seal()
	if st.AppendArchitectureSet(ctx, "p", target) == nil {
		t.Fatal("broken NOW reference accepted")
	}
}

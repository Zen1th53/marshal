package app

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/Zen1th53/marshal/internal/marshal"
	"github.com/Zen1th53/marshal/internal/store"
)

// With no verified worker recorded, Auto verifies one itself (the planner's
// own provider first) instead of holding the plan for the owner to ask.
func TestEnsurePlannerWorkersVerifiesOneItself(t *testing.T) {
	ctx := context.Background()
	db, err := store.Open(ctx, filepath.Join(t.TempDir(), "state.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	bin := t.TempDir()
	for _, name := range []string{"claude", "codex"} {
		if err := os.WriteFile(filepath.Join(bin, name), []byte("#!/bin/sh\necho '"+name+" 1.0'\n"), 0o700); err != nil {
			t.Fatal(err)
		}
	}
	t.Setenv("PATH", bin)
	r := &Runtime{store: db}
	if got := r.PlannerWorkers(ctx, "claude", marshal.DefaultSettings()); len(got) != 0 {
		t.Fatalf("fixture must start with no verified worker: %v", got)
	}
	var tried []string
	old := verifyPlannerWorker
	t.Cleanup(func() { verifyPlannerWorker = old })
	verifyPlannerWorker = func(_ context.Context, _ *Runtime, provider string) error {
		tried = append(tried, provider)
		return nil
	}
	workers, failures := r.EnsurePlannerWorkers(ctx, "claude", marshal.DefaultSettings())
	if len(workers) != 1 || workers[0] != "claude" || len(failures) != 0 {
		t.Fatalf("Auto must pick the planner's own provider: %v %v", workers, failures)
	}
	// A provider that cannot be verified is reported, and the next one is tried.
	verifyPlannerWorker = func(_ context.Context, _ *Runtime, provider string) error {
		if provider == "claude" {
			return errors.New("probe failed")
		}
		return nil
	}
	workers, failures = r.EnsurePlannerWorkers(ctx, "claude", marshal.DefaultSettings())
	if len(workers) != 1 || workers[0] != "codex" || len(failures) != 1 {
		t.Fatalf("expected codex after claude failed: %v %v", workers, failures)
	}
}

//go:build !governed

package tui

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/Zen1th53/marshal/internal/app"
	"github.com/Zen1th53/marshal/internal/proposalmcp"
	"github.com/Zen1th53/marshal/internal/store"
)

func checkAdoptedPlannerMCP(t *testing.T, w *Workspace, root string) {
	t.Helper()
	args, env, dir, err := prepareMarshalLaunch("claude", root, nil, "Test planner", false, "")
	if err != nil {
		t.Fatal(err)
	}
	defer dir.remove()
	_, env, _, err = w.prepareProposalMCP(t.Context(), "claude", root, args, env, dir)
	if err != nil {
		t.Errorf("planner MCP launch: %v", err)
		return
	}
	for _, entry := range env {
		if path, ok := strings.CutPrefix(entry, "MARSHAL_PROPOSAL_MCP_CONFIG="); ok {
			cfg, err := proposalmcp.LoadConfig(path)
			if err != nil || cfg.ProjectRoot != root {
				t.Fatalf("MCP project root: %q, %v", cfg.ProjectRoot, err)
			}
			return
		}
	}
	t.Fatal("missing MCP broker configuration")
}

func seedAdoptionArchitecture(t *testing.T, rt *app.Runtime) func(*app.Runtime) {
	t.Helper()
	ctx, root := t.Context(), rt.ProjectRoot()
	if err := os.WriteFile(filepath.Join(root, "main.go"), []byte("package main\n\nfunc main() {}\n"), 0600); err != nil {
		t.Fatal(err)
	}
	for _, args := range [][]string{{"add", "main.go"}, {"commit", "-m", "Add source for architecture"}} {
		cmd := exec.Command("git", args...)
		cmd.Dir = root
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v: %s", args, err, out)
		}
	}
	if draft, err := rt.RegisterProjectStructureDraft(ctx); err != nil || !draft.Registered {
		t.Fatalf("register architecture: %+v, %v", draft, err)
	}
	if _, _, err := rt.RecordProjectContractOperatorInstruction(ctx, "adoption", app.StructureLaunch, "browser:adoption", store.BrowserAcceptanceInstruction, time.Now().UTC().Add(time.Second)); err != nil {
		t.Fatal(err)
	}
	if applied, err := rt.ApplyOwnerAcceptedProjectContract(ctx); err != nil || !applied {
		t.Fatalf("accept architecture: %v, %v", applied, err)
	}
	before, err := rt.Store().ReadAcceptedProjectContract(ctx, rt.ProjectContractBinding())
	if err != nil {
		t.Fatal(err)
	}
	return func(adopted *app.Runtime) {
		after, err := adopted.Store().ReadAcceptedProjectContract(ctx, adopted.ProjectContractBinding())
		if err != nil || after.Digest != before.Digest {
			t.Fatalf("adopted accepted architecture: %s, %v", after.Digest, err)
		}
	}
}

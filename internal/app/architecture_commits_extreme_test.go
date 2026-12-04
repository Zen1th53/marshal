//go:build !governed

package app

import (
	"context"
	"encoding/json"
	"errors"
	"os/exec"
	"strings"
	"testing"

	"github.com/Zen1th53/marshal/internal/projectcontext"
)

func gitTest(t *testing.T, dir string, args ...string) string {
	t.Helper()
	cmd := exec.Command("git", append([]string{"-c", "user.name=t", "-c", "user.email=t@example.test", "-c", "commit.gpgsign=false"}, args...)...)
	cmd.Dir = dir
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("git %v: %v %s", args, err, out)
	}
	return strings.TrimSpace(string(out))
}

func TestArchitectureHistoryMarksLifecycleGuardChanges(t *testing.T) {
	r := architectureServerRuntime(t)
	c, _ := requiredAcceptedContextFixture(t, r)
	c.Logic = []projectcontext.Lifecycle{{
		ID: "approval", Component: "core", Source: "docs/flow.md",
		Steps:       []projectcontext.LifecycleStep{{ID: "pending", Label: "Pending", Lane: "Review", Kind: "state"}},
		Transitions: []projectcontext.LifecycleEdge{{ID: "retry", From: "pending", To: "pending", Guard: "Owner approves"}},
	}}
	c = acceptWatchContract(t, r, c, "initial-lifecycle")
	r.recordArchitectureCommit(t.Context(), r.ProjectRoot(), "", "accepted", "")

	c.Logic[0].Transitions[0].Guard = "Owner approves the current request"
	acceptWatchContract(t, r, c, "revised-guard")
	gitTest(t, r.ProjectRoot(), "commit", "--allow-empty", "-m", "Revise guard")
	r.recordArchitectureCommit(t.Context(), r.ProjectRoot(), "", "accepted", "")
	gitTest(t, r.ProjectRoot(), "commit", "--allow-empty", "-m", "Keep architecture")
	r.recordArchitectureCommit(t.Context(), r.ProjectRoot(), "", "merged", "")

	history, err := r.ArchitectureHistory(t.Context(), "core", 10)
	if err != nil || len(history) != 3 || history[0].Changed || !history[1].Changed || history[2].Changed {
		t.Fatalf("expected only the guard revision to mark the component changed: %+v, %v", history, err)
	}
}

func TestArchitectureAtCommitScopesLifecyclesBeforeSizeLimit(t *testing.T) {
	r := architectureServerRuntime(t)
	c, _ := requiredAcceptedContextFixture(t, r)
	c.Components = append(c.Components,
		projectcontext.Component{ID: "api", Responsibility: "Receive requests", Paths: []string{"api"}},
		projectcontext.Component{ID: "handler", Parent: "api", Responsibility: "Handle requests", Paths: []string{"api/handler"}},
		projectcontext.Component{ID: "billing", Responsibility: "Record charges", Paths: []string{"billing"}},
	)
	for _, component := range []string{"api", "handler", "billing"} {
		lifecycle := projectcontext.Lifecycle{
			ID: component, Component: component, Source: "docs/flow.md",
			Steps: []projectcontext.LifecycleStep{{ID: "ready", Label: "Ready", Lane: "Work", Kind: "state"}},
		}
		if component == "billing" {
			lifecycle.Transitions = []projectcontext.LifecycleEdge{{
				ID: "retry", From: "ready", To: "ready", Guard: strings.Repeat("Confirm the prior attempt failed. ", 330),
			}}
		}
		c.Logic = append(c.Logic, lifecycle)
	}
	acceptWatchContract(t, r, c, "scoped-lifecycles")
	r.recordArchitectureCommit(t.Context(), r.ProjectRoot(), "", "accepted", "")

	service := &MCPService{runtime: r}
	if _, err := service.ProjectContract(t.Context(), MCPLaunch{}, "project_contract_at_commit", json.RawMessage(`{}`)); !errors.Is(err, projectcontext.ErrBudget) {
		t.Fatalf("unfiltered historical read should exceed the size limit: %v", err)
	}
	raw, err := service.ProjectContract(t.Context(), MCPLaunch{}, "project_contract_at_commit", json.RawMessage(`{"component":"api"}`))
	if err != nil {
		t.Fatal(err)
	}
	var at ArchitectureAt
	if err := json.Unmarshal(raw, &at); err != nil {
		t.Fatal(err)
	}
	if at.Contract == nil || len(at.Contract.Logic) != 2 || at.Contract.Logic[0].Component != "api" || at.Contract.Logic[1].Component != "handler" {
		t.Fatalf("expected lifecycles for api and its child: %s", raw)
	}
}

func TestArchitectureIsBoundToCommitsExactly(t *testing.T) {
	ctx := context.Background()
	repo := runtimeRepo(t)
	if _, err := Bootstrap(ctx, repo.Path()); err != nil {
		t.Fatal(err)
	}
	r, err := OpenWithOptions(ctx, repo.Path(), Options{})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { r.Close() })
	dir := r.ProjectRoot()

	before := gitTest(t, dir, "rev-parse", "HEAD")
	if at, err := r.ArchitectureAtCommit(ctx, "HEAD", ""); err != nil || at.Bound {
		t.Fatalf("nothing recorded yet must say so, got %+v %v", at, err)
	}
	contract, _ := requiredAcceptedContextFixture(t, r)
	r.recordArchitectureCommit(ctx, dir, "", "accepted", "")
	r.recordArchitectureCommit(ctx, dir, "", "accepted", "") // recording twice changes nothing

	gitTest(t, dir, "commit", "--allow-empty", "-m", "one")
	gitTest(t, dir, "commit", "--allow-empty", "-m", "two")
	at, err := r.ArchitectureAtCommit(ctx, "HEAD", "")
	if err != nil || !at.Bound || at.Exact || at.Distance != 2 || at.BoundCommit != before || at.Contract.ID != contract.ID {
		t.Fatalf("HEAD two commits after acceptance: %+v %v", at, err)
	}
	if len(at.Bindings) != 1 || at.Bindings[0].Event != "accepted" {
		t.Fatalf("bindings = %+v", at.Bindings)
	}

	r.recordArchitectureCommit(ctx, dir, "", "merged", "fix")
	at, err = r.ArchitectureAtCommit(ctx, "HEAD", "core")
	if err != nil || !at.Exact || at.Bindings[0].Task != "fix" || len(at.Contract.Components) != 1 {
		t.Fatalf("merged HEAD: %+v %v", at, err)
	}
	if _, err := r.ArchitectureAtCommit(ctx, "HEAD", "nope"); err == nil {
		t.Fatal("an unknown component must be refused")
	}
	note := gitTest(t, dir, "notes", "--ref=marshal-architecture", "show", "HEAD")
	if !strings.Contains(note, `"event":"merged"`) || !strings.Contains(note, contract.ID) {
		t.Fatalf("git note = %s", note)
	}

	history, err := r.ArchitectureHistory(ctx, "core", 10)
	if err != nil || len(history) != 2 || history[0].Event != "merged" || history[1].Event != "accepted" || history[0].Component == nil {
		t.Fatalf("history = %+v %v", history, err)
	}
	for _, bad := range []string{"--output=x", "a..b", "HEAD;rm"} {
		if _, err := r.ArchitectureAtCommit(ctx, bad, ""); err == nil {
			t.Errorf("accepted commit argument %q", bad)
		}
	}
}

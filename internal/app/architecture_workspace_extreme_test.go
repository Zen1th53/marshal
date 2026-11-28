//go:build !governed

package app

import (
	"encoding/json"
	"testing"

	"github.com/Zen1th53/marshal/internal/architectureworkspace"
)

func TestArchitectureWorkspaceRetainsAdvisoryAndReviewerFindings(t *testing.T) {
	r, _ := conformanceRuntime(t, false)
	snapshot, err := r.ArchitectureWorkspace(t.Context(), architectureworkspace.Reviewer([]string{"internal/store/s.go:store: boundary mismatch"})...)
	if err != nil {
		t.Fatal(err)
	}
	if len(snapshot.Layouts) == 0 {
		t.Fatal("accepted diagram missing")
	}
	api := snapshot.Findings["api"]
	if len(api) != 1 || api[0].Source != "conformance" {
		t.Fatalf("advisory conformance missing: %#v", api)
	}
	store := snapshot.Findings["store"]
	if len(store) != 1 || store[0].Source != "reviewer" {
		t.Fatalf("reviewer finding missing: %#v", store)
	}
	if len(snapshot.Areas["web"]) != 1 {
		t.Fatalf("unimplemented child not rolled up: %#v", snapshot.Areas)
	}
}

func TestArchitectureRevisionStaysFrozenWhenHeadMoves(t *testing.T) {
	r, dir := conformanceRuntime(t, false)
	if _, err := r.ArchitectureWorkspace(t.Context()); err != nil {
		t.Fatal(err)
	}
	before, err := r.ArchitectureSetHistory(t.Context(), "NOW", 1)
	if err != nil {
		t.Fatal(err)
	}
	if !before.ReadOnly || before.StaleBaseline || before.Selected == nil {
		t.Fatal("invalid initial historical view")
	}
	frozen, _ := json.Marshal(before.Layouts)
	writeRepoFile(t, dir, "internal/api/h.go", "package api\n")
	gitTest(t, dir, "commit", "-am", "Update service")
	after, err := r.ArchitectureSetHistory(t.Context(), "NOW", 1)
	if err != nil {
		t.Fatal(err)
	}
	actual, _ := json.Marshal(after.Layouts)
	if !after.StaleBaseline || string(actual) != string(frozen) {
		t.Fatal("history changed or moved HEAD not disclosed")
	}
	if len(after.History) != 1 || after.Baseline.Commit != before.Baseline.Commit {
		t.Fatal("historical baseline changed")
	}
}

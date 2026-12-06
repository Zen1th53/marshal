//go:build !governed

package app

import (
	"encoding/json"
	"reflect"
	"slices"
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
	var child *architectureworkspace.Finding
	for _, finding := range snapshot.Findings["login"] {
		if finding.Source == "conformance" && finding.Title == "No tracked implementation files for this component" {
			child = &finding
			break
		}
	}
	if child == nil || !slices.Contains(snapshot.Members["web"], "block: login") || !slices.ContainsFunc(snapshot.Areas["web"], func(f architectureworkspace.Finding) bool { return reflect.DeepEqual(f, *child) }) {
		t.Fatalf("unimplemented child not rolled up: %#v", snapshot.Areas)
	}
}

func TestArchitectureWorkspaceIgnoresMarshalState(t *testing.T) {
	r, dir := conformanceRuntime(t, false)
	before, err := r.ArchitectureWorkspace(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	reportBefore, err := r.ArchitectureConformance(t.Context(), "HEAD")
	if err != nil {
		t.Fatal(err)
	}
	writeRepoFile(t, dir, ".marshal/runtime.go", "package state\n")
	gitTest(t, dir, "add", "-f", ".marshal/runtime.go")
	gitTest(t, dir, "commit", "-m", "tracked runtime state")
	after, err := r.ArchitectureWorkspace(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	reportAfter, err := r.ArchitectureConformance(t.Context(), "HEAD")
	if err != nil {
		t.Fatal(err)
	}
	for _, finding := range after.Records.Findings {
		if finding.Source == "conformance" && !slices.ContainsFunc(finding.Provenance, func(p architectureworkspace.Provenance) bool { return p.Commit == reportAfter.Commit }) {
			t.Fatalf("new HEAD provenance missing: %+v", finding)
		}
	}
	// A new HEAD records a new producer delivery even when only private state
	// changed. Compare workspace content separately from observation metadata.
	normalize := func(snapshot *architectureworkspace.Snapshot) {
		finding := func(f architectureworkspace.Finding) architectureworkspace.Finding {
			f.Provenance = nil
			f.EvidenceRevision = 0
			f.EvidenceAt = ""
			f.Updated = ""
			return f
		}
		for _, groups := range []map[string][]architectureworkspace.Finding{snapshot.Findings, snapshot.Areas} {
			for key, values := range groups {
				for i := range values {
					values[i] = finding(values[i])
				}
				groups[key] = values
			}
		}
		if snapshot.Drift != nil {
			// The badge names the commit it checked; HEAD moved on purpose.
			drift := *snapshot.Drift
			drift.Commit = ""
			snapshot.Drift = &drift
		}
		if snapshot.Records != nil {
			snapshot.Records.Revision = 0
			for key, value := range snapshot.Records.Findings {
				snapshot.Records.Findings[key] = finding(value)
			}
		}
	}
	normalize(&before)
	normalize(&after)
	reportAfter.Commit = reportBefore.Commit
	if !reflect.DeepEqual(reportBefore, reportAfter) || !reflect.DeepEqual(before, after) {
		t.Fatalf("runtime state changed conformance or workspace: before=%+v after=%+v workspace before=%+v after=%+v", reportBefore, reportAfter, before, after)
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

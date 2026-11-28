package architectureworkspace

import (
	"strings"
	"testing"
)

func TestFindingFreshnessUsesEvidenceTimeAndRetainsMissingAnchors(t *testing.T) {
	r := Records{
		Elements: map[string]Element{"block": {ID: "block", Kind: "block", Key: "renamed", Aliases: []string{"old"}, ChangedRevision: 2, ChangedAt: "2026-01-02T00:00:00Z"}},
		Findings: map[string]Finding{"finding": {ID: "finding", Anchors: []string{"old"}, Title: "Boundary", Status: "verified", Severity: "warning", Evidence: "checks.log", EvidenceRevision: 3, EvidenceAt: "2026-01-01T00:00:00Z"}},
	}
	r.RefreshFindings()
	f := r.Findings["finding"]
	if !f.Stale || f.Anchors[0] != "block" {
		t.Fatal("old timestamp or alias lost", f)
	}
	if !strings.Contains(FindingList(r.Overlay(Snapshot{})), "stale · verified") {
		t.Fatal("terminal silently presented verification")
	}
	f.EvidenceAt = "2026-01-03T00:00:00Z"
	r.Findings[f.ID] = f
	r.RefreshFindings()
	if r.Findings[f.ID].Stale {
		t.Fatal("current evidence marked stale")
	}
	delete(r.Elements, "block")
	r.RefreshFindings()
	snapshot := r.Overlay(Snapshot{})
	if !r.Findings[f.ID].Stale || len(snapshot.Areas[""]) != 1 {
		t.Fatal("unresolved finding disappeared", snapshot)
	}
}

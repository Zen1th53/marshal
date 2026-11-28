package store

import (
	"testing"
	"time"

	aw "github.com/Zen1th53/marshal/internal/architectureworkspace"
)

func TestArchitectureProducerDeliveryRegressionAndPartialReruns(t *testing.T) {
	st := openTestStore(t)
	ctx := t.Context()
	c := workspaceContract()
	observations := aw.WithProvenance(aw.Reviewer([]string{"src/api/a.go:api: boundary mismatch", "src/data/b.go:data: another mismatch"}), aw.Provenance{Delivery: "review-1", Commit: "candidate-1"})
	r, err := st.ObserveArchitectureWorkspace(ctx, "p", c, observations)
	if err != nil {
		t.Fatal(err)
	}
	if len(r.Findings) != 2 {
		t.Fatal(r.Findings)
	}
	rev := r.Revision
	r, err = st.ObserveArchitectureWorkspace(ctx, "p", c, observations)
	if err != nil || r.Revision != rev {
		t.Fatalf("duplicate changed workspace: %v %+v", err, r)
	}
	var id string
	for key, f := range r.Findings {
		if f.Part == "api" {
			id = key
		}
	}
	r, err = st.SetArchitectureFindingStatus(ctx, "p", id, "verified", "checks/api.log", r.Revision)
	if err != nil {
		t.Fatal(err)
	}
	rev = r.Revision
	r, err = st.ObserveArchitectureWorkspace(ctx, "p", c, observations[:1])
	if err != nil || r.Revision != rev || r.Findings[id].Status != "verified" {
		t.Fatalf("replay lost closure: %+v %v", r, err)
	}
	// A distinct failing delivery is a regression, even after explicit verification.
	regression := aw.WithProvenance(aw.Reviewer([]string{"src/api/a.go:api: boundary mismatch"}), aw.Provenance{Delivery: "review-2", Commit: "candidate-2"})
	r, err = st.ObserveArchitectureWorkspace(ctx, "p", c, regression)
	if err != nil {
		t.Fatal(err)
	}
	if len(r.Findings) != 2 || r.Findings[id].Status != "open" || len(r.Findings[id].Provenance) != 2 {
		t.Fatal(r.Findings)
	}
	rev = r.Revision
	r, err = st.ObserveArchitectureWorkspace(ctx, "p", c, nil)
	if err != nil || r.Revision != rev {
		t.Fatalf("partial empty rerun changed findings: %v %+v", err, r)
	}
	r, err = st.SetArchitectureFindingStatus(ctx, "p", id, "verified", "checks/new.log", r.Revision)
	if err != nil {
		t.Fatal(err)
	}
	r, err = st.ObserveArchitectureWorkspace(ctx, "p", c, observations[:1])
	if err != nil || r.Findings[id].Status != "verified" {
		t.Fatalf("old delivery reopened closure: %v %+v", err, r.Findings[id])
	}
}

func TestArchitectureAnchorRenameMoveDeleteAndStaleEvidence(t *testing.T) {
	st := openTestStore(t)
	ctx := t.Context()
	c := workspaceContract()
	obs := aw.WithProvenance(aw.Reviewer([]string{"src/api/a.go:api: mismatch"}), aw.Provenance{Delivery: "initial"})
	r, err := st.ObserveArchitectureWorkspace(ctx, "p", c, obs)
	if err != nil {
		t.Fatal(err)
	}
	var id string
	for key := range r.Findings {
		id = key
	}
	element, _ := r.Resolve("api")
	r, err = st.SetArchitectureFindingStatus(ctx, "p", id, "verified", "checks/api.log", r.Revision)
	if err != nil {
		t.Fatal(err)
	}
	if r.Findings[id].Stale {
		t.Fatal("new closure stale", r.Findings[id])
	}
	r, err = st.RenameArchitectureElement(ctx, "p", element.ID, "gateway", r.Revision)
	if err != nil {
		t.Fatal(err)
	}
	c.Components[1].ID = "gateway"
	c.Connections[0].From = "gateway"
	r, err = st.SeedArchitectureWorkspace(ctx, "p", c)
	if err != nil {
		t.Fatal(err)
	}
	f := r.Findings[id]
	if !f.Stale || f.Anchors[0] != element.ID {
		t.Fatal("rename lost anchor/freshness", f)
	}
	c.Components[1].Paths = []string{"moved/api"}
	r, err = st.SeedArchitectureWorkspace(ctx, "p", c)
	if err != nil {
		t.Fatal(err)
	}
	if !r.Findings[id].Stale {
		t.Fatal("move did not stale evidence")
	}
	// Old evidence delivered after a move remains stale.
	old := aw.WithProvenance(aw.Reviewer([]string{"src/api/a.go:api: mismatch"}), aw.Provenance{Delivery: "late", ObservedAt: time.Now().Add(-time.Hour).UTC().Format(time.RFC3339Nano)})
	r, err = st.ObserveArchitectureWorkspace(ctx, "p", c, old)
	if err != nil {
		t.Fatal(err)
	}
	if len(r.Findings) != 1 || !r.Findings[id].Stale {
		t.Fatal("alias or old evidence lost", r.Findings)
	}
	c.Components = c.Components[:1]
	c.Connections = nil
	r, err = st.SeedArchitectureWorkspace(ctx, "p", c)
	if err != nil {
		t.Fatal(err)
	}
	if !r.Findings[id].Stale || len(r.Overlay(aw.Snapshot{}).Areas[""]) != 1 {
		t.Fatal("deleted anchor hidden", r.Findings)
	}
}

func TestArchitectureDesignReviewReplayAndExplicitAlias(t *testing.T) {
	st := openTestStore(t)
	ctx := t.Context()
	obs := aw.DesignReview("Unresolved boundary risk", aw.Provenance{Delivery: "design-1"})
	r, err := st.ObserveArchitectureFindings(ctx, "p", obs)
	if err != nil {
		t.Fatal(err)
	}
	rev := r.Revision
	r, err = st.ObserveArchitectureFindings(ctx, "p", obs)
	if err != nil || r.Revision != rev || len(r.Findings) != 1 {
		t.Fatalf("design replay: %v %+v", err, r)
	}
	for _, f := range r.Findings {
		if f.Status != "open" || f.Source != "design-review" {
			t.Fatal(f)
		}
	}
}

func TestArchitectureAreaEvidenceSurvivesUnchangedSeed(t *testing.T) {
	st := openTestStore(t)
	ctx := t.Context()
	c := workspaceContract()
	r, err := st.SeedArchitectureWorkspace(ctx, "p", c)
	if err != nil {
		t.Fatal(err)
	}
	area, _ := r.Resolve("area:service")
	r, err = st.ObserveArchitectureWorkspace(ctx, "p", c, []aw.Finding{{Title: "Scope risk", Source: "reviewer", Anchors: []string{area.ID}}})
	if err != nil {
		t.Fatal(err)
	}
	var id string
	for key := range r.Findings {
		id = key
	}
	r, err = st.EditArchitectureArea(ctx, "p", area.ID, r.Revision, []aw.Member{{Kind: "path", ID: "src/api"}})
	if err != nil {
		t.Fatal(err)
	}
	r, err = st.SetArchitectureFindingStatus(ctx, "p", id, "verified", "checks/scope.log", r.Revision)
	if err != nil {
		t.Fatal(err)
	}
	rev := r.Revision
	r, err = st.SeedArchitectureWorkspace(ctx, "p", c)
	if err != nil || r.Revision != rev || r.Findings[id].Stale {
		t.Fatalf("unchanged area invalidated new evidence: %v %+v", err, r.Findings[id])
	}
}

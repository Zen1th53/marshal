//go:build !governed

package app

import (
	"testing"

	"github.com/Zen1th53/marshal/internal/marshal"
)

func TestArchitectureProducersPersistBeforeWorkspaceRead(t *testing.T) {
	r, dir := conformanceRuntime(t, true)
	s := &MarshalService{runtime: r, Repository: dir}
	head := gitTest(t, dir, "rev-parse", "HEAD")
	task := marshal.Task{PlanTaskID: "boundary-task", Components: []string{"store"}}
	handIn := marshal.HandIn{ResultCommit: head, FilesTouched: []string{"internal/api/h.go"}}
	if _, err := s.architectureHandInCheck(t.Context(), task, handIn, false); err != nil {
		t.Fatal(err)
	}
	review := marshal.Review{Reviewer: "reviewer", ArchitectureMismatches: []string{"internal/store/s.go:store: boundary mismatch"}}
	if err := s.observeArchitectureReview(t.Context(), marshal.Run{}, task, handIn, review); err != nil {
		t.Fatal(err)
	}
	receipt := marshal.DesignReviewReceipt{SessionID: "review-session", DraftDigest: "draft", Findings: "Unresolved design risk"}
	if err := r.persistArchitectureFindings(t.Context(), designReviewObservations(receipt)); err != nil {
		t.Fatal(err)
	}
	records, err := r.store.ReadArchitectureWorkspace(t.Context(), r.ProjectID())
	if err != nil {
		t.Fatal(err)
	}
	sources := map[string]bool{}
	for _, f := range records.Findings {
		sources[f.Source] = true
		if len(f.Provenance) != 1 {
			t.Fatal("missing provenance", f)
		}
	}
	for _, source := range []string{"conformance", "reviewer", "design-review"} {
		if !sources[source] {
			t.Fatal("missing source", source, records.Findings)
		}
	}
	rev := records.Revision
	if err := s.observeArchitectureReview(t.Context(), marshal.Run{}, task, handIn, review); err != nil {
		t.Fatal(err)
	}
	if err := r.persistArchitectureFindings(t.Context(), designReviewObservations(receipt)); err != nil {
		t.Fatal(err)
	}
	records, err = r.store.ReadArchitectureWorkspace(t.Context(), r.ProjectID())
	if err != nil || records.Revision != rev {
		t.Fatalf("delivery replay changed storage: %v %+v", err, records)
	}
	snapshot, err := r.ArchitectureWorkspace(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	found := 0
	for _, f := range snapshot.Findings["store"] {
		if f.Source == "reviewer" {
			found++
		}
	}
	if found != 1 {
		t.Fatalf("reviewer finding not attached exactly once: %+v", snapshot.Findings)
	}
}

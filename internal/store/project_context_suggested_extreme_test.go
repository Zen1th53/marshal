//go:build !governed

package store

import (
	"testing"
	"time"

	"github.com/Zen1th53/marshal/internal/model"
)

func hasObligation(list []string, id string) bool {
	for _, v := range list {
		if v == id {
			return true
		}
	}
	return false
}

// An architecture rule that restates a memory record an agent saved and the
// owner never confirmed is not enforced by the final check: it is not one of
// the obligations the assessor must pass. Before, the planner's restatement of
// an unconfirmed record ("every public function has a docstring") failed the
// final check four times against old code.
func TestFinalCheckDoesNotEnforceRuleFromUnconfirmedMemory(t *testing.T) {
	s, a, o, envelope, _ := architectureFixture(t)
	accepted, err := s.ReadAcceptedProjectContract(t.Context(), a.Binding.Project)
	if err != nil {
		t.Fatal(err)
	}
	if len(accepted.Contract.Invariants) == 0 {
		t.Fatal("fixture has no invariant")
	}
	before, err := s.ReadProjectArchitectureReview(t.Context(), a, o.VerificationID, o.VerificationVersion, envelope)
	if err != nil {
		t.Fatal(err)
	}
	if !hasObligation(before.Obligations, "invariant:0") {
		t.Fatalf("fixture invariant is not enforced to begin with: %v", before.Obligations)
	}
	now := time.Now().UTC()
	rec := model.MemoryRecordV2{ID: "MEM-agent-suggestion", ProjectID: a.Binding.Project.StorageID, Revision: 1, Kind: model.MemoryKindDecision, Lifecycle: model.MemoryCandidate, Authority: model.AuthorityAgent,
		Confidence: model.ConfidenceInferred, Title: "Saved by the planner", Body: "Project convention: " + accepted.Contract.Invariants[0], Scope: "project", ScopeID: a.Binding.Project.StorageID,
		ObservedAt: now, ValidFrom: now, CreatedAt: now, UpdatedAt: now, Source: model.MemorySource{Kind: "agent", Reference: "planner"}}
	rec.ContentDigest = rec.CanonicalDigest()
	if err := s.WriteMemoryV2(t.Context(), rec); err != nil {
		t.Fatal(err)
	}
	after, err := s.ReadProjectArchitectureReview(t.Context(), a, o.VerificationID, o.VerificationVersion, envelope)
	if err != nil {
		t.Fatal(err)
	}
	if hasObligation(after.Obligations, "invariant:0") {
		t.Fatalf("a rule restating unconfirmed memory is still enforced: %v", after.Obligations)
	}
	suggested, err := s.SuggestedProjectInvariants(t.Context(), a.Binding.Project.StorageID, accepted.Contract.Invariants)
	if err != nil || suggested[0] != rec.ID {
		t.Fatalf("the rule is not reported as suggested by %s: %v %v", rec.ID, suggested, err)
	}
}

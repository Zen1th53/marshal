package verification

import (
	"testing"
	"time"
)

func actionSession() Session {
	now := time.Now().UTC()
	return Session{ID: "verify-action", Version: 1, Binding: Binding{ProjectID: "project", GoalID: "goal", GoalRevision: 1, PlanID: "plan", PlanVersion: 1, RunID: "run", RunVersion: 1, TreeDigest: "tree", EnvironmentDigest: "environment"}, State: VerifiedComplete, Criteria: []Criterion{{ID: "criterion", Mandatory: true, ClaimIDs: []string{"claim"}}}, Claims: []Claim{{ID: "claim", CriterionID: "criterion", SemanticScope: []string{"tests"}, EvidenceIDs: []string{"evidence"}}}, Evidence: []Evidence{{ID: "evidence", ClaimID: "claim", Status: StatusPass, ContentDigest: "digest", TreeDigest: "tree", EnvironmentDigest: "environment", Attempts: 1, Passes: 1}}, RequiredChecks: map[string]Status{"checks": StatusPass}, CreatedAt: now, UpdatedAt: now}
}
func TestNewVerificationVersionInvalidatesAttestation(t *testing.T) {
	session := actionSession()
	a, err := NewCompletionAttestation("old", session, "bundle", "operator", time.Now())
	if err != nil {
		t.Fatal(err)
	}
	if err := AttestationCurrent(a, session); err != nil {
		t.Fatalf("current attestation: %v", err)
	}
	session.Version++
	if err := AttestationCurrent(a, session); err != ErrBindingMismatch {
		t.Fatalf("old attestation error = %v, want binding mismatch", err)
	}
}

package app

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/Zen1th53/marshal/internal/marshal"
	"github.com/Zen1th53/marshal/internal/verification"
)

// A checker that did not accept the result gave an answer only when nothing else
// was wrong with the check. With another fault beside it the check stopped.
func TestRefusalWithAnotherFaultIsNoVerdict(t *testing.T) {
	for _, tc := range []struct {
		name    string
		change  func(*marshal.VerifierEvidence)
		verdict bool
	}{
		{"nothing else", func(*marshal.VerifierEvidence) {}, true},
		{"another commit", func(e *marshal.VerifierEvidence) { e.Commit = "other" }, false},
		{"no session of its own", func(e *marshal.VerifierEvidence) { e.FreshSession = false }, false},
		{"no session named", func(e *marshal.VerifierEvidence) { e.SessionID = "" }, false},
		{"another question", func(e *marshal.VerifierEvidence) { e.InputDigest = "sha256:other" }, false},
		{"no question", func(e *marshal.VerifierEvidence) { e.InputDigest = "" }, false},
		{"no checker", func(e *marshal.VerifierEvidence) { e.Reviewer = "" }, false},
		{"no provider", func(e *marshal.VerifierEvidence) { e.Provider = "" }, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s, _ := marshalFixture(t, 1)
			startIntegrityRun(t, s, marshal.Budget{})
			run, _, err := s.load(t.Context(), "run")
			if err != nil {
				t.Fatal(err)
			}
			const head = "c0ffee"
			s.IndependentVerify = func(_ context.Context, run marshal.Run, head string, session verification.Session) (marshal.VerifierEvidence, error) {
				record := marshal.VerifierEvidence{SessionID: "fresh-verifier-session", FreshSession: true, Reviewer: "verifier:test", Provider: "test", Commit: head, Verdict: "fail",
					InputDigest: verifierInputDigest(run, head, session)}
				tc.change(&record)
				return record, &finalCheckRefusedError{head: head, findings: []string{"The file is empty"}, text: "independent verification refused"}
			}
			err = s.captureIndependentVerification(t.Context(), "run", run, head, verification.Session{})
			if err == nil {
				t.Fatal("a refused result was accepted")
			}
			refusal := finalCheckRefusal(err)
			if (refusal != nil) != tc.verdict {
				t.Fatalf("counts as a verdict: %v, want %v: %v", refusal != nil, tc.verdict, err)
			}
			if tc.verdict && !strings.Contains(refusal.reason(), "The file is empty.") {
				t.Errorf("the verdict says %q", refusal.reason())
			}
			var said *finalCheckRefusedError
			if !errors.As(err, &said) {
				t.Errorf("what the checker found is lost: %v", err)
			}
		})
	}
}

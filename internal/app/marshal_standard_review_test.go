package app

import (
	"context"
	"strings"
	"testing"

	"github.com/Zen1th53/marshal/internal/marshal"
	"github.com/Zen1th53/marshal/internal/verification"
)

func TestHandInRequiresIndependentCrossReview(t *testing.T) {
	ctx := context.Background()
	for _, scenario := range []string{"unavailable", "worker-session", "refused", "fresh-session-fallback"} {
		t.Run(scenario, func(t *testing.T) {
			s, _ := marshalFixture(t, 1)
			if _, err := s.StartPlanning(ctx, "run", "write", marshal.Budget{}); err != nil {
				t.Fatal(err)
			}
			_, err := s.Approve(ctx, "run")
			if err != nil {
				t.Fatal(err)
			}
			d, err := s.Dispatch(ctx, "run", "a", "write")
			if err != nil {
				t.Fatal(err)
			}
			h, err := s.CollectHandIn(ctx, "run", d)
			if err != nil {
				t.Fatal(err)
			}
			s.CrossReview = nil
			if scenario != "unavailable" {
				s.CrossReview = func(context.Context, marshal.Task, marshal.HandIn, marshal.Control) (marshal.Review, string, error) {
					verdict := marshal.VerdictAccept
					provider := h.Provider
					if scenario == "refused" {
						verdict, provider = marshal.VerdictReturn, "other"
					}
					review := marshal.Review{Verdict: verdict, Reviewer: "independent", EvidenceRefs: []string{"result:" + h.ResultCommit}}
					if scenario == "refused" {
						review.Reasons = []string{"optional style suggestion"}
					}
					if scenario == "fresh-session-fallback" {
						review.FreshSession, review.SessionID = true, "fresh-independent"
					}
					review.Model = "synthetic-reviewer-1" // as the runtime sets it
					return review, provider, nil
				}
			}
			v, err := s.Review(ctx, "run", "a", knownCharge())
			if scenario == "refused" {
				saved, readErr := s.Store.GetMarshalReview(ctx, "run", "a", 1)
				independent := saved.Value.Independent
				if err != nil || v != marshal.VerdictAccept || readErr != nil || independent == nil || independent.Verdict != marshal.VerdictAccept || !strings.Contains(strings.Join(independent.Notes, " "), "optional style suggestion") {
					t.Fatalf("blockerless return: %s %+v %v %v", v, independent, err, readErr)
				}
				own := saved.Value
				own.Model, own.Reviewer = "synthetic-reviewer-2", "marshal:codex"
				if _, err := s.Store.SetMarshalReview(ctx, "run", "a", 9, own); err != nil {
					t.Fatal(err)
				}
				if again, err := s.Store.GetMarshalReview(ctx, "run", "a", 9); err != nil || again.Value.Model != "synthetic-reviewer-2" || again.Value.Reviewer != "marshal:codex" {
					t.Fatalf("the stored review is %+v %v", again.Value, err)
				}
				if independent.Model != "synthetic-reviewer-1" {
					t.Fatalf("the record names the reviewer's model as %q", independent.Model)
				}
				return
			}
			if scenario == "fresh-session-fallback" {
				if err != nil || v != marshal.VerdictAccept {
					t.Fatalf("fresh same-provider review refused: %s %v", v, err)
				}
				return
			}
			if err == nil && v == marshal.VerdictAccept {
				t.Fatal("hand-in accepted without an independent acceptance")
			}
			stored, _, loadErr := s.load(ctx, "run")
			if loadErr != nil {
				t.Fatal(loadErr)
			}
			if stored.Tasks[0].State == marshal.Accepted || stored.Tasks[0].State == marshal.Merged {
				t.Fatalf("task accepted: %+v", stored.Tasks[0])
			}
			if scenario == "unavailable" && (stored.Pause == nil || !strings.Contains(stored.Pause.Reason, "cross-review")) {
				t.Fatalf("missing review pause: %+v", stored.Pause)
			}
		})
	}
}

func TestRunCannotCloseWithoutIndependentFinalCheck(t *testing.T) {
	ctx := context.Background()
	s, _ := marshalFixture(t, 1)
	if _, err := s.StartPlanning(ctx, "run", "write", marshal.Budget{}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Approve(ctx, "run"); err != nil {
		t.Fatal(err)
	}
	d, err := s.Dispatch(ctx, "run", "a", "write")
	if err != nil {
		t.Fatal(err)
	}
	if _, err = s.CollectHandIn(ctx, "run", d); err != nil {
		t.Fatal(err)
	}
	s.CrossReview = func(_ context.Context, _ marshal.Task, h marshal.HandIn, _ marshal.Control) (marshal.Review, string, error) {
		return marshal.Review{Verdict: marshal.VerdictAccept, Reviewer: "independent", EvidenceRefs: []string{"result:" + h.ResultCommit}}, "other", nil
	}
	if v, err := s.Review(ctx, "run", "a", knownCharge()); err != nil || v != marshal.VerdictAccept {
		t.Fatalf("review: %s %v", v, err)
	}
	if err := s.Merge(ctx, "run", "a"); err != nil {
		t.Fatal(err)
	}
	s.ModelProvider = "model"
	s.VerifierProvider = func(context.Context, marshal.Run) (string, error) { return "other", nil }
	s.IndependentVerify = nil
	if err := deliverAsOwner(t, s, "run"); err == nil {
		t.Fatal("run closed without a final checker")
	}
	run, _, err := s.load(ctx, "run")
	if err != nil {
		t.Fatal(err)
	}
	if run.State == marshal.Closed || run.Pause == nil || !strings.Contains(run.Pause.Detail, "independent verifier") {
		t.Fatalf("missing verification pause: %+v", run)
	}
	// Even a selected verifier must supply a passing, commit-bound final check.
	if _, err := s.Resume(ctx, "run"); err != nil {
		t.Fatal(err)
	}
	s.IndependentVerify = func(context.Context, marshal.Run, string, verification.Session) (marshal.VerifierEvidence, error) {
		return marshal.VerifierEvidence{Verdict: "fail"}, nil
	}
	if err := deliverAsOwner(t, s, "run"); err == nil {
		t.Fatal("run closed after a refused final check")
	}
	run, _, err = s.load(ctx, "run")
	if err != nil {
		t.Fatal(err)
	}
	if run.State == marshal.Closed {
		t.Fatal("run closed")
	}
}

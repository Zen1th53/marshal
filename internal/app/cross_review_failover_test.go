package app

import (
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/Zen1th53/marshal/internal/marshal"
)

const agyAuthFailure = "Marshal model turn: exit status 1: Authentication required. Please visit the URL to log in (authentication failed or timed out)"
const codexReviewRejection = "The 'old-model' model is not supported when using Codex with a ChatGPT account."

func crossReviewFixture(t *testing.T, tools ...string) (*Runtime, *MarshalService) {
	t.Helper()
	r := openNetpolRuntime(t)
	bin := t.TempDir()
	for _, name := range tools {
		if err := os.WriteFile(filepath.Join(bin, name), []byte("#!/bin/sh\n"), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	t.Setenv("PATH", bin)
	s := r.Marshal()
	if s == nil {
		t.Fatal("no marshal service")
	}
	return r, s
}

func runCrossReview(t *testing.T, r *Runtime, s *MarshalService, worker string, turn func(string) (marshal.Review, error)) (marshal.Review, string, []string, error) {
	var ran []string
	review, provider, err := r.crossReviewFailover(t.Context(), s, "claude", marshal.Task{PlanTaskID: "sub"}, marshal.HandIn{Provider: worker}, func(p string) (marshal.Review, error) {
		ran = append(ran, p)
		return turn(p)
	})
	return review, provider, ran, err
}

func TestCrossReviewFailsOverFromAuthFailure(t *testing.T) {
	if !providerLimitFallback {
		t.Skip("review failover is a private-edition behaviour")
	}
	r, s := crossReviewFixture(t, "agy", "claude", "codex")
	var activity []string
	s.RecordActivity = func(line string) { activity = append(activity, line) }
	review, provider, ran, err := runCrossReview(t, r, s, "codex", func(p string) (marshal.Review, error) {
		if p == "agy" {
			return marshal.Review{}, &cliLaunchFailure{cause: errors.New("exit status 1"), stderr: []byte(agyAuthFailure), text: agyAuthFailure}
		}
		return marshal.Review{Verdict: marshal.VerdictAccept}, nil
	})
	if err != nil || provider == "agy" || provider == "codex" || len(ran) != 2 || ran[0] != "agy" || review.Verdict != marshal.VerdictAccept {
		t.Fatalf("review=%v provider=%q ran=%v err=%v", review.Verdict, provider, ran, err)
	}
	if len(activity) != 1 || !strings.Contains(activity[0], "authentication required") {
		t.Fatalf("activity = %q", activity)
	}
}

func TestCrossReviewPausesWithoutEligibleAlternative(t *testing.T) {
	r, s := crossReviewFixture(t, "agy")
	_, _, ran, err := runCrossReview(t, r, s, "codex", func(string) (marshal.Review, error) {
		return marshal.Review{}, &cliLaunchFailure{cause: errors.New("exit status 1"), stderr: []byte(agyAuthFailure), text: agyAuthFailure}
	})
	if err == nil || !strings.Contains(err.Error(), "Authentication required") || len(ran) != 1 {
		t.Fatalf("ran=%v err=%v", ran, err)
	}
	if providerLimitFallback && !strings.Contains(err.Error(), "no other reviewer provider is eligible") {
		t.Fatalf("reason not stated: %v", err)
	}
}

func TestCrossReviewModelRejectionFallsBack(t *testing.T) {
	for _, exhausted := range []bool{false, true} {
		name := "alternative accepts"
		if exhausted {
			name = "providers exhausted"
		}
		t.Run(name, func(t *testing.T) {
			r, s := crossReviewFixture(t, "codex", "claude")
			var activity []string
			s.RecordActivity = func(line string) { activity = append(activity, line) }
			rejected := errors.New(codexReviewRejection)
			var ran []string
			// Neither reviewer is the task's worker. The Marshal's own
			// provider is the second choice for an independent fresh session.
			review, provider, err := r.crossReviewFailover(t.Context(), s, "claude", marshal.Task{PlanTaskID: "a"}, marshal.HandIn{Provider: "agy"}, func(p string) (marshal.Review, error) {
				ran = append(ran, p)
				if p == "codex" || exhausted {
					return marshal.Review{}, rejected
				}
				return marshal.Review{Verdict: marshal.VerdictAccept}, nil
			})
			if !providerLimitFallback {
				if !slices.Equal(ran, []string{"codex"}) || !errors.Is(err, rejected) || len(activity) != 0 {
					t.Fatalf("reviewers=%v err=%v activity=%v", ran, err, activity)
				}
				return
			}
			if !slices.Equal(ran, []string{"codex", "claude"}) || len(activity) != 1 || !strings.Contains(activity[0], "model not supported") {
				t.Fatalf("reviewers=%v activity=%v", ran, activity)
			}
			if exhausted {
				if !errors.Is(err, rejected) || !strings.Contains(err.Error(), "no other reviewer provider is eligible") {
					t.Fatalf("exhaustion error: %v", err)
				}
			} else if err != nil || provider != "claude" || review.Verdict != marshal.VerdictAccept {
				t.Fatalf("review=%+v provider=%q err=%v", review, provider, err)
			}
		})
	}
}

func TestCrossReviewSkipsDisabledProviderInSameRun(t *testing.T) {
	r, s := crossReviewFixture(t, "agy", "claude", "codex")
	_, first, _, _ := runCrossReview(t, r, s, "codex", func(string) (marshal.Review, error) { return marshal.Review{Verdict: marshal.VerdictAccept}, nil })
	if first != "agy" {
		t.Skipf("agy is not the preferred reviewer here (%s)", first)
	}
	settings, err := s.Store.GetMarshalSettings(t.Context(), s.ProjectID)
	if err != nil {
		t.Fatal(err)
	}
	if err := settings.Value.SetProviderEnabled("agy", false); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Store.SetMarshalSettings(t.Context(), s.ProjectID, settings.Value, settings.Revision); err != nil {
		t.Fatal(err)
	}
	_, second, ran, err := runCrossReview(t, r, s, "codex", func(string) (marshal.Review, error) { return marshal.Review{Verdict: marshal.VerdictAccept}, nil })
	if err != nil || second == "agy" || len(ran) != 1 {
		t.Fatalf("provider=%q ran=%v err=%v", second, ran, err)
	}
}

func TestCrossReviewReturnVerdictIsNotOverridden(t *testing.T) {
	r, s := crossReviewFixture(t, "agy", "claude", "codex")
	review, provider, ran, err := runCrossReview(t, r, s, "codex", func(string) (marshal.Review, error) {
		return marshal.Review{Verdict: marshal.VerdictReturn}, nil
	})
	if err != nil || review.Verdict != marshal.VerdictReturn || len(ran) != 1 || provider != ran[0] {
		t.Fatalf("review=%v provider=%q ran=%v err=%v", review.Verdict, provider, ran, err)
	}
}

// A provider out of credits is not chosen again for the next review of the
// run: the review then runs in a fresh session of the worker's own provider
// (never without a review), and the pause says what the owner can do.
func TestCrossReviewDoesNotRetryAProviderOutOfCredits(t *testing.T) {
	if !providerLimitFallback {
		t.Skip("review failover is a private-edition behaviour")
	}
	providerHealth.Reset()
	t.Cleanup(providerHealth.Reset)
	r, s := crossReviewFixture(t, "claude", "codex")
	_, _, ran, err := runCrossReview(t, r, s, "claude", func(p string) (marshal.Review, error) {
		if p == "claude" {
			// Only Codex is out of credits. Claude can start a new session on the next review.
			return marshal.Review{}, ErrMarshalTurnTimeout
		}
		return marshal.Review{}, errors.New("Marshal model turn: exit status 1: Your workspace is out of credits")
	})
	if err == nil || !strings.Contains(err.Error(), "no other reviewer provider is eligible") || !slices.Equal(ran, []string{"codex", "claude"}) {
		t.Fatalf("first review ran=%v err=%v", ran, err)
	}
	review, provider, ran, err := runCrossReview(t, r, s, "claude", func(p string) (marshal.Review, error) {
		return marshal.Review{Verdict: marshal.VerdictAccept}, nil
	})
	if err != nil || provider != "claude" || !slices.Equal(ran, []string{"claude"}) || review.Verdict != marshal.VerdictAccept {
		t.Fatalf("second review provider=%q ran=%v err=%v", provider, ran, err)
	}
}

func TestCrossReviewPauseNamesTheOwnersOptions(t *testing.T) {
	_, s := crossReviewFixture(t, "claude", "codex")
	run := marshal.Run{Settings: marshal.DefaultSettings()}
	if err := run.Settings.SetProviderEnabled("codex", false); err != nil {
		t.Fatal(err)
	}
	got := strings.Join(crossReviewResolutions(run, errors.New("Your workspace is out of credits")), "\n")
	_ = s
	for _, want := range []string{"press y", "codex-enabled on", "setting cross-review", "/marshal settings cross-review off", "approve"} {
		if !strings.Contains(strings.ToLower(got), strings.ToLower(want)) {
			t.Fatalf("resolutions lack %q:\n%s", want, got)
		}
	}
}

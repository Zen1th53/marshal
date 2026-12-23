package app

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/Zen1th53/marshal/internal/marshal"
	"github.com/Zen1th53/marshal/internal/model"
	"github.com/Zen1th53/marshal/internal/verification"
)

// checkFailoverFixture merges one task and verifies it, leaving the run ready
// to close. Provider "agy" fails every check with the live-trial error; the
// returned counter records which providers were asked.
func checkFailoverFixture(t *testing.T, providers ...string) (*MarshalService, *[]string) {
	t.Helper()
	resetCheckFailures()
	t.Cleanup(resetCheckFailures)
	ctx := context.Background()
	s, _ := marshalFixture(t, 1)
	asked := &[]string{}
	s.VerifierProvider = func(_ context.Context, run marshal.Run) (string, error) {
		for _, p := range providers {
			if _, bad := s.checkUnusable(run, p); !bad {
				return p, nil
			}
		}
		return "", errIndependentVerifierUnavailable
	}
	good := s.IndependentVerify
	s.IndependentVerify = func(ctx context.Context, run marshal.Run, head string, session verification.Session) (marshal.VerifierEvidence, error) {
		p, err := s.VerifierProvider(ctx, run)
		if err != nil {
			return marshal.VerifierEvidence{}, err
		}
		*asked = append(*asked, p)
		if p == "agy" {
			return marshal.VerifierEvidence{}, errors.New("agy produced no structured Marshal output: command permission denied")
		}
		ev, err := good(ctx, run, head, session)
		ev.Provider = p
		return ev, err
	}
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
	if v, err := s.Review(ctx, "run", "a", knownCharge()); err != nil || v != marshal.VerdictAccept {
		t.Fatalf("review %s %v", v, err)
	}
	if err = s.Merge(ctx, "run", "a"); err != nil {
		t.Fatal(err)
	}
	return s, asked
}

func TestFinalCheckFailsOverFromAgyAndKeepsItOut(t *testing.T) {
	ctx := context.Background()
	s, asked := checkFailoverFixture(t, "agy", "claude")
	if result, err := s.VerifyMerged(ctx, "run", knownCharge()); err != nil || result != verification.VerifiedComplete {
		t.Fatalf("verify %s %v", result, err)
	}
	if got := strings.Join(*asked, ","); got != "agy,claude" {
		t.Fatalf("the check must move from agy to claude once, asked %q", got)
	}
	run, _, _ := s.load(ctx, "run")
	if reason, bad := s.checkUnusable(run, "agy"); !bad || !strings.Contains(reason, "permission denied") {
		t.Fatalf("agy must be recorded unusable for checks with its reason: %q %v", reason, bad)
	}
}

func TestFinalCheckPausesPlainlyWhenNoCheckerLeftAndRetryDoesNotRepeat(t *testing.T) {
	ctx := context.Background()
	s, asked := checkFailoverFixture(t, "agy")
	if _, err := s.VerifyMerged(ctx, "run", knownCharge()); err == nil {
		t.Fatal("a check no provider can run must not pass")
	}
	run, _, _ := s.load(ctx, "run")
	if run.Pause == nil || !strings.Contains(run.Pause.Reason, "No other qualified AI tool") || !strings.Contains(run.Pause.Reason, "permission denied") {
		t.Fatalf("pause must name what failed and that nothing else is left: %+v", run.Pause)
	}
	before := len(*asked)
	if _, err := s.Resume(ctx, "run"); err == nil {
		t.Log("resume returned no error")
	}
	if len(*asked) != before {
		t.Fatalf("a retry must not ask the failed provider again: %v", *asked)
	}
}

// A changed final-provider or provider switch must reach the retry of a run
// that was approved earlier: the check reads the project's current settings.
func TestPausedFinalCheckFollowsCurrentCheckerSettings(t *testing.T) {
	ctx := context.Background()
	s, _ := checkFailoverFixture(t, "agy")
	run, _, err := s.load(ctx, "run")
	if err != nil {
		t.Fatal(err)
	}
	rec, err := s.Store.GetMarshalSettings(ctx, s.ProjectID)
	if err != nil {
		t.Fatal(err)
	}
	next := rec.Value
	next.ReviewPolicy.FinalProvider = "claude"
	if err := next.SetProviderEnabled("agy", false); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Store.SetMarshalSettings(ctx, s.ProjectID, next, rec.Revision); err != nil {
		t.Fatal(err)
	}
	got := s.checkerRun(ctx, run)
	policy := got.EffectiveReviewPolicy()
	if policy.FinalProvider != "claude" || got.Settings.ProviderEnabled("agy") {
		t.Fatalf("the pending check must follow the new settings: %+v enabled(agy)=%v", policy, got.Settings.ProviderEnabled("agy"))
	}
	if gaps := marshal.FinalCheckerGaps("agy", true, !got.Settings.ProviderEnabled("agy"), "", policy); len(gaps) == 0 {
		t.Fatal("agy must be excluded after it is turned off")
	}
	if gaps := marshal.FinalCheckerGaps("claude", true, !got.Settings.ProviderEnabled("claude"), "", policy); len(gaps) != 0 && !strings.Contains(strings.Join(gaps, ","), "MCP") && !strings.Contains(strings.Join(gaps, ","), "identity") {
		t.Fatalf("claude must qualify: %v", gaps)
	}
	if run.EffectiveReviewPolicy().FinalProvider == "claude" {
		t.Fatal("the run's own approved policy must stay unchanged")
	}
}

func TestPausedRunCanBeClosedWithoutDelivery(t *testing.T) {
	ctx := context.Background()
	s, _ := checkFailoverFixture(t, "agy")
	if _, err := s.VerifyMerged(ctx, "run", knownCharge()); err == nil {
		t.Fatal("expected the final check to pause")
	}
	before := marshalGit(t, s.Repository, "rev-parse", "refs/heads/main")
	integration, _, err := s.CloseUndelivered(ctx, "run")
	if err != nil || !strings.Contains(integration, "integration") {
		t.Fatalf("close paused run: %q %v", integration, err)
	}
	run, _, _ := s.load(ctx, "run")
	if run.State != marshal.Closed || run.Pause != nil || run.DeliveryKind != DeliveryNotDelivered {
		t.Fatalf("run must be closed and marked not delivered: %+v", run)
	}
	if after := marshalGit(t, s.Repository, "rev-parse", "refs/heads/main"); after != before {
		t.Fatal("closing without delivery must not move the target branch")
	}
	if marshalGit(t, s.Repository, "rev-parse", "--verify", "refs/heads/"+integration) == "" {
		t.Fatal("the integration branch must stay")
	}
	if _, _, err := s.CloseUndelivered(ctx, "run"); err == nil {
		t.Fatal("a closed run cannot be closed again")
	}
}

func TestCheckerIdentityPauseNeedsOwner(t *testing.T) {
	s, _ := checkFailoverFixture(t, "claude")
	ctx := t.Context()
	run, rev, err := s.load(ctx, "run")
	if err != nil {
		t.Fatal(err)
	}
	cause := &checkerIdentityError{"codex", "Codex did not confirm which model answered."}
	if !errors.Is(s.pauseUnavailableVerifier(ctx, "run", run, rev, cause), cause) {
		t.Fatal("lost refusal")
	}
	run, _, err = s.load(ctx, "run")
	if err != nil || run.Pause == nil || run.Pause.UnidentifiedChecker != "codex" || run.Pause.Reason != cause.reason || run.FinalCheckOverride() != nil {
		t.Fatal(run.Pause, err)
	}
	if err := s.ChooseRetryChecker(ctx, "run", run.Pause.NoticeID, "claude"); !errors.Is(err, model.ErrUnauthorized) {
		t.Fatal(err)
	}
}

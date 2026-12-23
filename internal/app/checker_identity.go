package app

import (
	"context"
	"errors"
	"slices"

	"github.com/Zen1th53/marshal/internal/harness"
	"github.com/Zen1th53/marshal/internal/marshal"
	"github.com/Zen1th53/marshal/internal/model"
	"github.com/Zen1th53/marshal/internal/projectcontext"
)

// A missing identity is neither a verdict on the code nor a design change.
type checkerIdentityError struct{ provider, reason string }

func (e *checkerIdentityError) Error() string { return e.reason }
func (e *checkerIdentityError) Unwrap() error { return projectcontext.ErrReviewPending }

func bindCheckerFailure(p *marshal.Pause, cause error) {
	var missing *checkerIdentityError
	if errors.As(cause, &missing) {
		p.UnidentifiedChecker = missing.provider
	}
}

// ReadyCheckers reads existing checks only. Launch repeats model selection and
// the full verifier admission, including the current provider switches.
func (s *MarshalService) ReadyCheckers(ctx context.Context, run marshal.Run) []string {
	if s == nil || s.runtime == nil || run.Pause == nil || run.Pause.UnidentifiedChecker == "" {
		return nil
	}
	var out []string
	for _, p := range s.runtime.ReviewProviderOptions(ctx) {
		if p == run.Pause.UnidentifiedChecker {
			continue
		}
		if _, bad := s.checkUnusable(run, p); bad {
			continue
		}
		policy := run.EffectiveReviewPolicy()
		policy.FinalProvider = p
		if len(marshal.FinalCheckerGaps(p, true, false, "", policy)) != 0 {
			continue
		}
		profile, err := s.Store.GetHarnessProfile(ctx, marshalHarnessName(p))
		if err != nil || !s.roleProfileReady(profile) || len(profile.SupportedModels) == 0 || harnessReverifyNative(*profile) {
			continue
		}
		version := s.runtime.ProviderCheckSnapshot(p).Version
		if version == "" {
			version = profile.InstalledVersion
		}
		if !harness.AssessGovernance(*profile, version, s.clock()).Governed() {
			continue
		}
		out = append(out, p)
	}
	return out
}

// ChooseRetryChecker binds the owner's choice to this exact stop. It grants
// no verification or delivery authority and changes no project settings.
func (s *MarshalService) ChooseRetryChecker(ctx context.Context, id, notice, provider string) error {
	if err := s.requireSafetyOwner(ctx); err != nil {
		return err
	}
	writer := s.runWriter(id)
	if !writer.mu.TryLock() {
		return model.ErrConflict
	}
	defer writer.mu.Unlock()
	run, rev, err := s.load(ctx, id)
	if err != nil {
		return err
	}
	if run.State != marshal.AwaitingUser || run.Pause == nil || notice == "" || run.Pause.NoticeID != notice ||
		run.Pause.Code != marshal.CodeVerificationStopped || run.Pause.Action != marshal.PauseResume || !slices.Contains(s.ReadyCheckers(ctx, run), provider) {
		return model.ErrConflict
	}
	run.RetryChecker = provider
	return s.save(ctx, id, run, rev)
}

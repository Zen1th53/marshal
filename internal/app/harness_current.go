package app

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/Zen1th53/marshal/internal/adapter/providers"
	"github.com/Zen1th53/marshal/internal/buildversion"
	"github.com/Zen1th53/marshal/internal/constitution"
	"github.com/Zen1th53/marshal/internal/harness"
	"github.com/Zen1th53/marshal/internal/marshal"
	"github.com/Zen1th53/marshal/internal/model"
)

// currentHarnessProfile is provider's verified capability profile for the
// CLI installed now. When none is recorded, it expired, or the CLI was
// updated since it was probed, Marshal runs the probe itself instead of
// asking the owner for /harness verify: a provider updating itself is never
// a reason for work to stop. The probe still runs the real CLI and records
// evidence, so nothing is trusted that was not just observed.
func (r *Runtime) currentHarnessProfile(ctx context.Context, provider string) (*model.HarnessProfile, string, error) {
	profile, installed, err := r.currentHarnessProfileForModel(ctx, provider, "", false)
	if err != nil && installed != "" {
		return nil, installed, selfVerifyFailed(provider, installed, "", err)
	}
	return profile, installed, err
}

// selfVerifyFailed is the refusal when Marshal could not verify provider's
// installed CLI itself: it says what failed and names the command that
// retries, for modelName when one was asked for.
func selfVerifyFailed(provider, installed, modelName string, err error) error {
	if modelName == "" {
		modelName = "<model>"
	}
	return fmt.Errorf("%w: verified harness profile required for %s; Marshal tried to verify %s %s itself and it failed (%v); fix that, or run /harness verify %s %s to retry", model.ErrUnavailable, provider, provider, installed, err, provider, modelName)
}

func (r *Runtime) currentHarnessProfileForModel(ctx context.Context, provider, modelName string, nativeAGY bool) (*model.HarnessProfile, string, error) {
	installed := installedCLIVersion(ctx, provider)
	if installed == "" {
		return nil, "", fmt.Errorf("%w: %s is not installed or does not answer --version", model.ErrUnavailable, provider)
	}
	profile, err := r.store.GetHarnessProfile(ctx, marshalHarnessName(provider))
	if err != nil && !errors.Is(err, model.ErrNotFound) {
		return nil, installed, err
	}
	if profile != nil && profile.MarshalVersion == buildversion.Version && !profile.ExpiresAt.IsZero() && strings.TrimSpace(profile.DefaultModel) != "" && strings.TrimSpace(profile.ProbeEvidenceID) != "" &&
		(modelName == "" || providers.ContainsModel(provider, profile.SupportedModels, modelName)) &&
		r.ProviderCheckSnapshot(provider).Auth.Status != AuthStatusNotSignedIn &&
		((nativeAGY && profile.InstalledVersion == installed && profile.IsFresh(time.Now().UTC())) ||
			(!nativeAGY && harness.AssessGovernance(*profile, installed, time.Now().UTC()).State == constitution.GovernanceVerified)) {
		return profile, installed, nil
	}
	if modelName == "" {
		preferred := ""
		if profile != nil && profile.InstalledVersion == installed {
			preferred = strings.TrimSpace(profile.DefaultModel)
		}
		modelName, err = r.SelectMarshalRoleModel(ctx, "builder", provider, "", preferred)
		if err != nil {
			return nil, installed, err
		}
	}
	verify := r.VerifyMarshalWorker
	if nativeAGY {
		verify = func(ctx context.Context, _ string, modelName string) (model.HarnessProfile, error) {
			return r.VerifyNativeAgyWorker(ctx, modelName)
		}
	}
	fresh, err := verify(ctx, provider, modelName)
	if err != nil {
		return nil, installed, err
	}
	r.noteProviderSessionSucceeded(provider)
	return &fresh, fresh.InstalledVersion, nil
}

// currentVerifiedWorker reports whether provider has a current verified
// harness profile for the installed CLI, the same test plan import applies.
func (r *Runtime) currentVerifiedWorker(ctx context.Context, provider string) bool {
	return r.workerIneligibilityReason(ctx, provider) == ""
}

func (r *Runtime) workerIneligibilityReason(ctx context.Context, provider string) string {
	if provider == "agy" && !privateAGYEnabled() {
		return "AGY is unavailable in this edition"
	}
	if reason, limited := r.providerLimited(provider); limited {
		return "provider cooldown: " + reason
	}
	profile, err := r.store.GetHarnessProfile(ctx, marshalHarnessName(provider))
	if err != nil || profile == nil {
		return "no recorded harness profile"
	}
	if strings.TrimSpace(profile.DefaultModel) == "" || strings.TrimSpace(profile.ProbeEvidenceID) == "" {
		return "harness profile has no verified default model or probe evidence"
	}
	assessment := harness.AssessGovernance(*profile, installedCLIVersion(ctx, provider), time.Now().UTC())
	if assessment.State != constitution.GovernanceVerified {
		return strings.Join(assessment.Reasons, "; ")
	}
	return ""
}

// PlannerWorkers lists the workers with a current verified profile that the
// operator has enabled. It reads evidence and the installed CLI version
// without starting a provider session. Dispatch still verifies every route.
func (r *Runtime) PlannerWorkers(ctx context.Context, planner string, settings marshal.Settings) []string {
	if r == nil || r.store == nil {
		return nil
	}
	var workers []string
	for _, provider := range MarshalWorkers(planner) {
		if settings.ProviderEnabled(provider) && r.ProviderCheckSnapshot(provider).Auth.Status != AuthStatusNotSignedIn &&
			r.currentVerifiedWorker(ctx, provider) {
			workers = append(workers, provider)
		}
	}
	return workers
}

// verifyPlannerWorker is how Auto establishes a worker's harness profile
// itself; a test replaces it.
var verifyPlannerWorker = func(ctx context.Context, r *Runtime, provider string) error {
	_, _, err := r.currentHarnessProfile(ctx, provider)
	return err
}

// EnsurePlannerWorkers is PlannerWorkers for Auto: when no worker has a
// current verified profile yet, Marshal verifies one itself instead of
// holding the plan until the owner asks for a worker. It tries the enabled,
// signed-in providers in the default order (the planner's own among them) and
// stops at the first that verifies; every failure is returned with its reason
// so the planner can ask one clear question.
func (r *Runtime) EnsurePlannerWorkers(ctx context.Context, planner string, settings marshal.Settings) (workers, failures []string) {
	if workers = r.PlannerWorkers(ctx, planner, settings); len(workers) > 0 || r == nil || r.store == nil {
		return workers, nil
	}
	candidates := MarshalWorkers(planner)
	slices.SortStableFunc(candidates, func(a, b string) int {
		rank := func(p string) int {
			if p == planner {
				return 0
			}
			return 1
		}
		return rank(a) - rank(b)
	})
	for _, provider := range candidates {
		switch {
		case !settings.ProviderEnabled(provider):
			continue
		case r.ProviderCheckSnapshot(provider).Auth.Status == AuthStatusNotSignedIn:
			failures = append(failures, ProviderDisplayName(provider)+": not signed in")
			continue
		}
		if reason, limited := r.providerLimited(provider); limited {
			failures = append(failures, ProviderDisplayName(provider)+": limited ("+reason+")")
			continue
		}
		if err := verifyPlannerWorker(ctx, r, provider); err != nil {
			text := err.Error()
			if len(text) > 160 {
				text = text[:160]
			}
			failures = append(failures, ProviderDisplayName(provider)+": could not be verified ("+text+")")
			continue
		}
		return []string{provider}, failures
	}
	return nil, failures
}

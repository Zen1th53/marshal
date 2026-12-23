package app

import (
	"context"
	"errors"
	"strings"
	"time"

	"github.com/Zen1th53/marshal/internal/adapter/providers"
	"github.com/Zen1th53/marshal/internal/buildversion"
	"github.com/Zen1th53/marshal/internal/harness"
	"github.com/Zen1th53/marshal/internal/marshal"
	"github.com/Zen1th53/marshal/internal/model"
)

func (s *MarshalService) currentRoleProfile(ctx context.Context, provider string, p *model.HarnessProfile) bool {
	if !s.roleProfileReady(p) {
		return false
	}
	return harness.AssessGovernance(*p, installedCLIVersion(ctx, provider), s.clock()).Governed()
}

func (s *MarshalService) roleProfileReady(p *model.HarnessProfile) bool {
	return p != nil && p.MarshalVersion == buildversion.Version && !p.ExpiresAt.IsZero() &&
		!p.ProbedAt.After(s.clock()) && strings.TrimSpace(p.DefaultModel) != ""
}

// plansWithNativeAgy reports whether agy may plan on its native check. Where
// agy has no other check, the default edition would otherwise never let it be
// the Marshal. Building on a governed route still needs the confined check.
func plansWithNativeAgy(role, provider string) bool {
	return hostEdition() == hostEditionDefault && role == "planner" && provider == "agy" && AgyVerifiesNatively()
}

// passedRoleCheck reports whether p is a current check that role accepts.
func (s *MarshalService) passedRoleCheck(ctx context.Context, role, provider string, p *model.HarnessProfile) bool {
	return s.currentRoleProfile(ctx, provider, p) && (!harnessReverifyNative(*p) || plansWithNativeAgy(role, provider))
}

func (s *MarshalService) roleDispatch(run marshal.Run, t marshal.Task) bool {
	return s.runtime != nil && s.Store != nil && run.Process05Bound && t.Mode == marshal.Governed && t.ImportedResult == nil
}

// One sweep belongs to one selection, including every fallback. It never
// chooses a different provider. Routing and consent remain with the caller.
func (s *MarshalService) recheckRole(ctx context.Context, settings marshal.Settings, role string, run *marshal.Run, t marshal.Task) map[string]error {
	failures := map[string]error{}
	if s.runtime == nil || s.Store == nil {
		return failures
	}
	for _, provider := range MarshalProviders() {
		if ctx.Err() != nil || !settings.ProviderEnabled(provider) || provider == "agy" && !privateAGYEnabled() && !plansWithNativeAgy(role, provider) {
			continue
		}
		if installedCLIVersion(ctx, provider) == "" {
			continue
		}
		explicit, preferred := "", ""
		var bounds []string
		if run == nil {
			explicit = s.knowledgeRoleCLI(provider, s.Repository).ownerTurnModel(ctx)
		} else {
			candidate := t
			candidate.Worker = provider
			choice := s.dispatchWorkerChoice(ctx, settings, candidate)
			explicit = explicitWorkerModel(candidate, settings, choice)
			if choice != nil {
				preferred = choice.ModelArg
			}
			if p, err := s.Store.GetPlan(ctx, run.PlanID, run.PlanVersion); err == nil {
				route := p.Routes[t.PlanTaskID]
				if marshal.WorkerProviderID(route.Provider) == provider {
					if preferred == "" {
						preferred = route.Model
					}
					if !flexibleWorkerModels || !run.Process05Parallel {
						bounds = []string{route.Model}
						preferred = route.Model
					}
				}
			} else if !flexibleWorkerModels || !run.Process05Parallel {
				failures[provider] = err
				continue
			}
		}
		if run != nil && t.HasOwnerWorker() && marshal.WorkerProviderID(t.Worker) == provider && explicit == "" {
			explicit = preferred
		}
		if err := s.checkRoleProvider(ctx, settings, role, provider, explicit, preferred, bounds); err != nil {
			failures[provider] = err
		}
	}
	return failures
}

func (s *MarshalService) checkRoleProvider(ctx context.Context, settings marshal.Settings, role, provider, explicit, preferred string, bounds []string) error {
	fail := func(reason string) error { return &roleModelError{role: role, detail: provider + " " + reason} }
	switch s.runtime.roleAuth(ctx, provider) {
	case AuthStatusSignedIn:
	case AuthStatusNotSignedIn:
		return fail("is not signed in")
	default:
		return fail("sign-in could not be confirmed")
	}
	p, err := s.Store.GetHarnessProfile(ctx, marshalHarnessName(provider))
	if err != nil && !errors.Is(err, model.ErrNotFound) {
		return fail("check could not be read")
	}
	id, err := s.catalogRoleModel(ctx, settings, role, provider, explicit, preferred, bounds)
	if err != nil {
		return err
	}
	if providers.SameModel(provider, id, preferred) && explicit == "" {
		id = preferred
	}
	if s.passedRoleCheck(ctx, role, provider, p) {
		if providers.ContainsModel(provider, p.SupportedModels, id) {
			return nil
		}
		if bounds == nil && explicit == "" && len(p.SupportedModels) > 0 {
			if _, err = s.catalogRoleModel(ctx, settings, role, provider, "", preferred, p.SupportedModels); err == nil {
				return nil
			}
		}
	}
	if modelLimited(provider, id, time.Now()) || !s.runtime.reviewProviderHasRoom(provider, id) {
		return fail("is at its limit")
	}
	if plansWithNativeAgy(role, provider) {
		_, err = s.runtime.VerifyNativeAgyWorker(ctx, id)
	} else {
		_, err = s.runtime.VerifyMarshalWorker(ctx, provider, id)
	}
	message := "Re-checked " + provider + " " + id + " for " + role
	if err != nil {
		reason := roleCheckReason(err, id)
		message += ": " + reason + "."
		err = fail(reason)
	} else {
		s.runtime.noteProviderSessionSucceeded(provider)
		message += ": ready."
	}
	if s.RecordActivity != nil {
		s.RecordActivity(message)
	}
	return err
}

// A role dispatch owns its sweep, including retries on other providers.
// A new dispatch (including owner continue) starts with no results.
type roleSelection struct {
	service  *MarshalService
	role     string
	failures map[string]error
}

func (d *roleSelection) recheck(ctx context.Context, settings marshal.Settings) {
	if d.failures == nil {
		d.failures = d.service.recheckRole(ctx, settings, d.role, nil, marshal.Task{})
	}
}

func (d *roleSelection) selectModel(ctx context.Context, settings marshal.Settings, provider, explicit, preferred string, allowed []string) (string, error) {
	s := d.service
	provider = marshal.WorkerProviderID(provider)
	choose := func() (string, error) {
		if failure := d.failures[provider]; failure != nil {
			return "", failure
		}
		models := allowed
		if models == nil && s.runtime != nil && s.Store != nil && settings.ProviderEnabled(provider) {
			p, err := s.Store.GetHarnessProfile(ctx, marshalHarnessName(provider))
			if err == nil && s.passedRoleCheck(ctx, d.role, provider, p) {
				models = p.SupportedModels
			} else if installedCLIVersion(ctx, provider) != "" {
				return "", &roleModelError{role: d.role, detail: provider + " has not passed its check"}
			}
		}
		return s.catalogRoleModel(ctx, settings, d.role, provider, explicit, preferred, models)
	}
	id, err := choose()
	if err == nil || d.failures != nil {
		return id, err
	}
	d.recheck(ctx, settings)
	return choose()
}

// The closure lives only for one dispatch. Quota previews still use the
// read-only workerRoleModel and cannot consume a verification attempt.
//
// The second result is the model it would have chosen if that one had limit
// left, "" when no limit decided the choice.
func (s *MarshalService) builderSelector(ctx context.Context, run marshal.Run, settings marshal.Settings) func(marshal.Task, providerDispatch) (string, string, error) {
	var failures map[string]error
	return func(t marshal.Task, a providerDispatch) (string, string, error) {
		watched, note := watchModelLimit(ctx)
		id, err := s.workerRoleModel(watched, run, t, settings, a)
		if err == nil {
			return id, note.left(t.Worker, id), nil
		}
		if failures == nil {
			failures = s.recheckRole(ctx, settings, "builder", &run, t)
		}
		if failure := failures[marshal.WorkerProviderID(t.Worker)]; failure != nil {
			return "", note.model, failure
		}
		id, err = s.workerRoleModel(watched, run, t, settings, a)
		return id, note.left(t.Worker, id), err
	}
}

// roleCheckReason completes "<provider> …" for a check that did not pass.
func roleCheckReason(err error, id string) string {
	reason := "did not pass the provider check"
	var use *credentialUseError
	var command confinedCommandError
	switch {
	case errors.As(err, &use):
		reason = use.checkReason()
	case errors.As(err, &command):
		reason = "cannot run here: " + command.Error()
	case isProviderAuthFailure(err.Error()):
		reason = "is not signed in"
	case errors.Is(err, context.DeadlineExceeded), strings.Contains(err.Error(), "timed out"):
		reason = "timed out"
	case strings.Contains(err.Error(), "provider limit"):
		reason = "is at its limit"
	case errors.Is(err, errHarnessProbeReply):
		reason = "did not return the expected reply"
	case reviewModelRejection.MatchString(err.Error()):
		reason = "does not offer " + id
	}
	return reason
}

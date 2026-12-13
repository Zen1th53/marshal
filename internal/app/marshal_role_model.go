package app

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/Zen1th53/marshal/internal/adapter/providers"
	"github.com/Zen1th53/marshal/internal/marshal"
	"github.com/Zen1th53/marshal/internal/model"
	"github.com/Zen1th53/marshal/internal/project"
	"github.com/Zen1th53/marshal/internal/usage"
)

// NoStrongModel is the owner-facing reason a role could not start.
const NoStrongModel = "No strong model for "

type roleModelError struct {
	role, detail string
	taskID       string
}

func (e *roleModelError) Error() string {
	return NoStrongModel + e.role + ". " + e.detail + ". Waiting for the owner."
}

func modelChoicePause(pause *marshal.Pause, cause error) bool {
	var refusal *roleModelError
	if !errors.As(cause, &refusal) {
		return false
	}
	if refusal.taskID != "" {
		pause.TaskID = refusal.taskID
	}
	pause.Reason = RedactApprovalText(NoStrongModel + refusal.role + ". Waiting for the owner.")
	pause.Detail = RedactApprovalText(refusal.Error())
	pause.Resolutions = []string{"Choose a specific model or make a strong model available, then continue."}
	return true
}

func (e *roleModelError) Unwrap() error { return model.ErrUnavailable }

func (r *Runtime) roleSignInConfirmed(ctx context.Context, provider string) bool {
	auth := r.ProviderCheckSnapshot(provider).Auth.Status
	if auth == AuthStatusSignedIn || auth == AuthStatusNotSignedIn {
		return auth == AuthStatusSignedIn
	}
	if provider == "codex" {
		binary, err := project.FindBinary(provider)
		return err == nil && probeCodexAuthReadOnly(ctx, binary, time.Now()).Status == AuthStatusSignedIn
	}
	if r != nil {
		if r.store != nil {
			profile, err := r.store.GetHarnessProfile(ctx, marshalHarnessName(provider))
			if err == nil && profile != nil && profile.ProbeEvidenceID != "" &&
				!profile.ExpiresAt.IsZero() && profile.IsFresh(time.Now()) &&
				profile.InstalledVersion == installedCLIVersion(ctx, provider) {
				return true
			}
		}
		if polling := r.pollingService.Load(); polling != nil {
			q, _ := usage.DispatchQuota(polling.Quotas(), provider)
			return q.Known && !q.Stale && q.Err == "" && (q.From == "Claude subscription" || q.From == "agy /usage")
		}
	}
	return false
}

// selectRoleModel is shared by role turns and worker admission. An explicit
// model may be weak. Pins name providers and do not waive the strength rule.
func (s *MarshalService) selectRoleModel(ctx context.Context, settings marshal.Settings, role, provider, explicit, preferred string, allowed []string) (string, error) {
	provider = marshal.WorkerProviderID(provider)
	if !settings.ProviderEnabled(provider) {
		return "", &ProviderDisabledError{Provider: provider}
	}
	if explicit != "" {
		if _, err := project.FindBinary(provider); err != nil {
			return "", &roleModelError{role: role, detail: provider + " " + explicit + ": provider CLI is unavailable"}
		}
		if modelLimited(provider, explicit, time.Now()) {
			return "", s.runtime.reviewRoomError(provider, explicit)
		}
		if allowed != nil && !slices.Contains(allowed, explicit) {
			return "", &roleModelError{role: role, detail: provider + " " + explicit + ": outside the verified model binding"}
		}
		if !s.runtime.reviewProviderHasRoom(provider, explicit) {
			return "", s.runtime.reviewRoomError(provider, explicit)
		}
		return explicit, nil
	}
	catalog, err := s.workerCatalog(ctx, provider)
	if err != nil {
		return "", &roleModelError{role: role, detail: provider + ": " + reviewErrorText(err)}
	}
	signedIn := s.runtime.roleSignInConfirmed(ctx, provider)
	candidates := slices.Clone(catalog.Models)
	slices.SortStableFunc(candidates, func(a, b providers.Model) int {
		rank := func(id string) int {
			switch id {
			case preferred:
				return 0
			case catalog.Default:
				return 1
			}
			return 2
		}
		return rank(a.ID) - rank(b.ID)
	})
	var reasons []string
	for _, entry := range candidates {
		reason := providers.StrongModelRejection(entry)
		switch {
		case reason != "":
		case !signedIn:
			reason = "sign-in could not be confirmed"
		case allowed != nil && !slices.Contains(allowed, entry.ID):
			reason = "outside the verified model binding"
		case modelLimited(provider, entry.ID, time.Now()):
			reason = "at its limit"
		case !s.runtime.reviewProviderHasRoom(provider, entry.ID):
			reason = s.runtime.reviewRoomError(provider, entry.ID).wait.Detail()
		default:
			return entry.ID, nil
		}
		reasons = append(reasons, entry.ID+": "+reason)
	}
	if len(reasons) == 0 {
		reasons = append(reasons, "no models listed")
	}
	return "", &roleModelError{role: role, detail: provider + " (" + strings.Join(reasons, ", ") + ")"}
}

// RoleModelWarning describes an owner's weak or unclassified model choice.
func RoleModelWarning(role, provider, id string) string {
	if reason := providers.StrongModelRejection(providers.Model{ID: id}); id != "" && reason != "" {
		return fmt.Sprintf("Owner chose %s %s for %s. Warning: %s.", provider, id, role, reason)
	}
	return ""
}

func (s *MarshalService) warnRoleModel(role, provider, id string) {
	if warning := RoleModelWarning(role, provider, id); warning != "" && s.RecordActivity != nil {
		s.RecordActivity(warning)
	}
}

func (r *Runtime) SelectMarshalRoleModel(ctx context.Context, role, provider, explicit, preferred string) (string, error) {
	s := r.Marshal()
	if s == nil {
		return "", model.ErrUnavailable
	}
	settings, err := s.reviewSettings(ctx)
	if err != nil {
		return "", err
	}
	return s.selectRoleModel(ctx, settings, role, provider, explicit, preferred, nil)
}

// workerRoleModel respects the model bounds of an approved governed route.
// Native and non-Process 05 builds can use any eligible catalog entry.
func (s *MarshalService) workerRoleModel(ctx context.Context, run marshal.Run, t marshal.Task, settings marshal.Settings, admission providerDispatch) (string, error) {
	provider := marshal.WorkerProviderID(t.Worker)
	explicit := explicitWorkerModel(t, settings, admission.choice)
	preferred := admission.model
	var allowed []string
	if run.Process05Bound && t.Mode == marshal.Governed {
		profile, err := s.Store.GetHarnessProfile(ctx, marshalHarnessName(provider))
		if err != nil || profile == nil {
			return "", &roleModelError{role: "builder", detail: provider + ": no verified harness model binding"}
		}
		allowed = slices.Clone(profile.SupportedModels)
		if allowed == nil {
			allowed = []string{}
		}
		if !flexibleWorkerModels || !run.Process05Parallel {
			p, err := s.Store.GetPlan(ctx, run.PlanID, run.PlanVersion)
			if err != nil {
				return "", err
			}
			route := p.Routes[t.PlanTaskID]
			if marshal.WorkerProviderID(route.Provider) == provider {
				allowed = []string{route.Model}
				preferred = route.Model
			}
		}
	}
	id, err := s.selectRoleModel(ctx, settings, "builder", provider, explicit, preferred, allowed)
	return id, err
}

func explicitWorkerModel(t marshal.Task, settings marshal.Settings, c *marshal.WorkerChoice) string {
	if c != nil && c.Model != "" && (t.HasOwnerWorker() && !c.ByDefault || c.ByDefault && settings.HasWorkerModelDefault(t.Worker)) {
		return c.ModelArg
	}
	return ""
}

// architectureReviewCLI prefers a fresh provider that performed none of the
// approved run's work. A completion review cannot change the accepted drawing.
func (r *Runtime) architectureReviewCLI(ctx context.Context, executionRunID string) (*MarshalCLI, error) {
	s := r.Marshal()
	if s == nil {
		return nil, model.ErrUnavailable
	}
	settings, err := s.reviewSettings(ctx)
	if err != nil {
		return nil, err
	}
	var workers []string
	if run, err := r.Execution().Engine().GetRun(ctx, executionRunID); err == nil {
		for _, task := range run.Tasks {
			workers = append(workers, task.AssignedHarness)
		}
	}
	order := MarshalProviders()
	slices.SortStableFunc(order, func(a, b string) int {
		rank := func(provider string) int {
			value := 0
			if sameProviderAsWorker(provider, workers...) {
				value += 2
			}
			if provider != "claude" {
				value++
			}
			return value
		}
		return rank(a) - rank(b)
	})
	return s.strongRoleCLI(ctx, settings, "architecture reviewer", order)
}

// ArchitectureDrafter resolves an unpinned CLI request before the first turn.
func (r *Runtime) ArchitectureDrafter(ctx context.Context) (*MarshalCLI, error) {
	s := r.Marshal()
	if s == nil {
		return nil, model.ErrUnavailable
	}
	settings, err := s.reviewSettings(ctx)
	if err != nil {
		return nil, err
	}
	cli, err := s.strongRoleCLI(ctx, settings, "architecture drafter", MarshalProviders())
	if err == nil {
		cli.Dir = s.Repository
		cli.ProjectContext = r.MarshalArchitectureDiscoveryContext
	}
	return cli, err
}

func (s *MarshalService) strongRoleCLI(ctx context.Context, settings marshal.Settings, role string, order []string) (*MarshalCLI, error) {
	var reasons []string
	for _, candidate := range order {
		cli := s.knowledgeRoleCLI(candidate, "")
		explicit := cli.ownerTurnModel(ctx)
		id, err := s.selectRoleModel(ctx, settings, role, candidate, explicit, "", nil)
		if err == nil {
			cli.roleModel = id
			s.warnRoleModel(role, candidate, explicit)
			return cli, nil
		}
		var refusal *roleModelError
		if errors.As(err, &refusal) {
			reasons = append(reasons, refusal.detail)
		} else {
			reasons = append(reasons, reviewErrorText(err))
		}
	}
	if len(reasons) == 0 {
		reasons = append(reasons, "no provider CLI is installed")
	}
	return nil, &roleModelError{role: role, detail: strings.Join(reasons, "; ")}
}

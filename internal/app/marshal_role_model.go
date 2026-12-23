package app

import (
	"context"
	"errors"
	"fmt"
	providerspec "github.com/Zen1th53/marshal/internal/adapter/provider"
	"os"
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
	check        string // the command that checks the chosen model, when only that is missing
	// limited: a provider that could take the role has no limit left, so the
	// role can start once that limit resets; until is the earliest reset the
	// providers named, zero when none did.
	limited bool
	until   time.Time
}

// limitRefusal reports whether err left a provider out only for its limit.
func limitRefusal(err error) bool {
	var role *roleModelError
	var review *reviewStartError
	return errors.As(err, &role) && role.limited || errors.As(err, &review) && review.limit
}

// earlierReset is the earlier of two reset times; zero is unknown.
func earlierReset(a, b time.Time) time.Time {
	if a.IsZero() || !b.IsZero() && b.Before(a) {
		return b
	}
	return a
}

func (e *roleModelError) Error() string {
	return NoStrongModel + e.role + ". " + e.detail + ". Waiting for the owner."
}

// RoleCheckDetail is what stopped one engine ("codex did not pass the provider
// check"), without the words around it; "" for any other error.
func RoleCheckDetail(err error) string {
	var role *roleModelError
	if errors.As(err, &role) {
		return role.detail
	}
	return ""
}

func (e *roleModelError) resolution() string {
	if e.check != "" {
		return "Run " + e.check + ", then continue."
	}
	return modelChoiceResolution
}

const modelChoiceResolution = "Choose a specific model or make a strong model available, then continue."

// NoStrongModelReason returns the owner-facing explanation and next step
// for a role-model refusal, or an empty string for other failures.
func NoStrongModelReason(cause error) string {
	var refusal *roleModelError
	if !errors.As(cause, &refusal) {
		return ""
	}
	if reason := UncheckedModelReason(cause); reason != "" {
		return reason
	}
	return RedactApprovalText(NoStrongModel + refusal.role + ". " + refusal.detail + ". " + refusal.resolution())
}

// UncheckedModelReason is what the owner reads when only the check of the model
// he chose is missing, "" for any other cause. The command comes first: a screen
// may show only the beginning.
func UncheckedModelReason(cause error) string {
	var refusal *roleModelError
	if !errors.As(cause, &refusal) || refusal.check == "" {
		return ""
	}
	return RedactApprovalText("Run " + refusal.check + ", then try again: " + refusal.detail + ".")
}

func modelChoicePause(pause *marshal.Pause, cause error) bool {
	var refusal *roleModelError
	if !errors.As(cause, &refusal) {
		return false
	}
	if refusal.taskID != "" {
		pause.TaskID = refusal.taskID
	}
	pause.Reason = RedactApprovalText(refusal.Error())
	pause.Detail = RedactApprovalText(refusal.Error())
	pause.Resolutions = []string{refusal.resolution()}
	return true
}

func (e *roleModelError) Unwrap() error { return model.ErrUnavailable }

func modelCheckCommand(provider, id string) string { return "/harness verify " + provider + " " + id }

// RoleModelCheck is the command the owner has to run before role can start with
// the model he chose, "" when that model has passed the provider check.
func (r *Runtime) RoleModelCheck(ctx context.Context, role, provider, id string) string {
	s := r.Marshal()
	if s == nil || s.Store == nil || id == "" {
		return ""
	}
	p, err := s.Store.GetHarnessProfile(ctx, marshalHarnessName(provider))
	if err == nil && s.passedRoleCheck(ctx, role, provider, p) && providers.ContainsModel(provider, p.SupportedModels, id) {
		return ""
	}
	return modelCheckCommand(provider, id)
}

func (r *Runtime) roleAuth(ctx context.Context, provider string) ProviderAuthStatus {
	auth := r.ProviderCheckSnapshot(provider).Auth.Status
	if auth == AuthStatusSignedIn || auth == AuthStatusNotSignedIn {
		return auth
	}
	if provider == "codex" {
		binary, err := project.FindBinary(provider)
		if err == nil {
			return probeCodexAuthReadOnly(ctx, binary, time.Now()).Status
		}
		return AuthStatusNotProbed
	}
	if r != nil {
		if r.store != nil {
			profile, err := r.store.GetHarnessProfile(ctx, marshalHarnessName(provider))
			if err == nil && profile != nil && profile.ProbeEvidenceID != "" &&
				!profile.ExpiresAt.IsZero() && profile.IsFresh(time.Now()) &&
				profile.InstalledVersion == installedCLIVersion(ctx, provider) {
				return AuthStatusSignedIn
			}
		}
		if polling := r.pollingService.Load(); polling != nil {
			q, _ := usage.DispatchQuota(polling.Quotas(), provider)
			if q.Known && !q.Stale && q.Err == "" && (q.From == "Claude subscription" || q.From == "agy /usage") {
				return AuthStatusSignedIn
			}
		}
	}
	return auth
}

// Direct role turns have one candidate. Routers share a roleSelection
// across their candidates. Builder admission has its own route bounds.
func (s *MarshalService) selectRoleModel(ctx context.Context, settings marshal.Settings, role, provider, explicit, preferred string, allowed []string) (string, error) {
	if role == "builder" {
		return s.catalogRoleModel(ctx, settings, role, provider, explicit, preferred, allowed)
	}
	selection := roleSelection{service: s, role: role}
	return selection.selectModel(ctx, settings, provider, explicit, preferred, allowed)
}

// catalogRoleModel never probes the harness. An owner choice can use a weak model.
func (s *MarshalService) catalogRoleModel(ctx context.Context, settings marshal.Settings, role, provider, explicit, preferred string, allowed []string) (string, error) {
	provider = marshal.WorkerProviderID(provider)
	if !settings.ProviderEnabled(provider) {
		return "", &ProviderDisabledError{Provider: provider}
	}
	if explicit != "" {
		if _, err := project.FindBinary(provider); err != nil {
			return "", &roleModelError{role: role, detail: provider + " " + explicit + ": provider CLI is unavailable"}
		}
		if role != "builder" {
			if catalog, err := s.workerCatalog(ctx, provider); err == nil {
				explicit = s.accountModel(provider, explicit, catalog)
			}
		}
		if modelLimited(provider, explicit, time.Now()) {
			noteModelLimit(ctx, explicit)
			return "", s.runtime.reviewRoomError(provider, explicit)
		}
		if allowed != nil && !providers.ContainsModel(provider, allowed, explicit) {
			refusal := &roleModelError{role: role, detail: provider + " " + explicit + " was not confirmed by the provider"}
			if role != "builder" { // a builder's models are those of its approved route
				refusal.detail, refusal.check = provider+" "+explicit+" is not checked yet", modelCheckCommand(provider, explicit)
			}
			return "", refusal
		}
		if !s.runtime.reviewProviderHasRoom(provider, explicit) {
			refusal := s.runtime.reviewRoomError(provider, explicit)
			if refusal.limit {
				noteModelLimit(ctx, explicit)
			}
			return "", refusal
		}
		return explicit, nil
	}
	catalog, err := s.workerCatalog(ctx, provider)
	if err != nil {
		return "", &roleModelError{role: role, detail: provider + ": " + reviewErrorText(err)}
	}
	auth := s.runtime.roleAuth(ctx, provider)
	if auth == AuthStatusNotSignedIn {
		return "", &roleModelError{role: role, detail: provider + " is not signed in"}
	}
	candidates := slices.Clone(catalog.Models)
	slices.SortStableFunc(candidates, func(a, b providers.Model) int {
		rank := func(id string) int {
			switch {
			case providers.SameModel(provider, id, preferred):
				return 0
			case providers.SameModel(provider, id, catalog.Default):
				return 1
			}
			return 2
		}
		return rank(a.ID) - rank(b.ID)
	})
	var reasons []string
	var fallback string
	var limited bool
	var until time.Time
	for _, entry := range candidates {
		reason := providers.StrongModelRejection(entry)
		switch {
		case auth != AuthStatusSignedIn:
			reason = "sign-in could not be confirmed"
		case allowed != nil && !providers.ContainsModel(provider, allowed, entry.ID):
			reason = "not confirmed by the provider"
		case modelLimited(provider, entry.ID, time.Now()):
			if reason == "" {
				noteModelLimit(ctx, entry.ID)
				limited, until = true, earlierReset(until, s.limitReset(provider, entry.ID, time.Now()))
			}
			reason = "at its limit"
		case !s.runtime.reviewProviderHasRoom(provider, entry.ID):
			refusal := s.runtime.reviewRoomError(provider, entry.ID)
			if reason == "" && refusal.limit {
				noteModelLimit(ctx, entry.ID)
				limited, until = true, earlierReset(until, refusal.wait.ResetAt)
			}
			reason = refusal.wait.Detail()
		case reason != "":
			// A named reviewer may use a weaker model after all strong candidates.
			if fallback == "" && requestedReview(ctx) && ManualReviewProvider(ctx) == provider {
				fallback = entry.ID
			}
		default:
			return entry.ID, nil
		}
		reasons = append(reasons, entry.ID+": "+reason)
	}
	if fallback != "" {
		return fallback, nil
	}
	if len(reasons) == 0 {
		reasons = append(reasons, "no models listed")
	}
	return "", &roleModelError{role: role, detail: provider + " (" + strings.Join(reasons, ", ") + ")", limited: limited, until: until}
}

// accountModel replaces a stale setting only when the account lists models.
func (s *MarshalService) accountModel(provider, chosen string, catalog providers.Catalog) string {
	if chosen == "" || len(catalog.Models) == 0 {
		return chosen
	}
	fallback := ""
	if provider == "codex" {
		// Codex lists its preferred model first if the configured default is stale.
		fallback = catalog.Models[0].ID
	}
	for _, m := range catalog.Models {
		if providers.SameModel(provider, m.ID, chosen) || strings.EqualFold(m.Name, chosen) {
			return chosen
		}
		if m.Default || providers.SameModel(provider, m.ID, catalog.Default) {
			fallback = m.ID
		}
	}
	if fallback == "" {
		return chosen
	}
	line := manualOneLine(fmt.Sprintf("%s no longer offers %s. Using the account default %s.", provider, chosen, fallback))
	if s != nil && s.RecordActivity != nil {
		s.RecordActivity(line)
	} else {
		fmt.Fprintln(os.Stderr, line)
	}
	return fallback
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
	return r.RoleModelSweep(role)(ctx, provider, explicit, preferred)
}

// RoleModelSweep selects the model of one engine after the other for role. The
// engines that need a check are checked once for all of them, so the owner is
// not asked about the same sign-in for each engine in turn.
func (r *Runtime) RoleModelSweep(role string) func(ctx context.Context, provider, explicit, preferred string) (string, error) {
	sweep := roleSelection{role: role}
	return func(ctx context.Context, provider, explicit, preferred string) (string, error) {
		return r.selectSweepModel(ctx, &sweep, provider, explicit, preferred)
	}
}

// AgyCannotPlan reports agy in an edition that has no check it accepts for the
// Marshal. No model and no new check changes that.
func AgyCannotPlan(provider string) bool {
	return provider == "agy" && !privateAGYEnabled() && !plansWithNativeAgy("planner", provider)
}

func (r *Runtime) selectSweepModel(ctx context.Context, sweep *roleSelection, provider, explicit, preferred string) (string, error) {
	if sweep.role == "planner" && provider == "opencode" {
		return "", errors.New(providerspec.OpenCodeWorkerOnly)
	}
	if sweep.role == "planner" && AgyCannotPlan(provider) {
		return "", errors.New(providerspec.AgyNotGovernedMarshal)
	}
	s := r.Marshal()
	if s == nil {
		return "", model.ErrUnavailable
	}
	settings, err := s.reviewSettings(ctx)
	if err != nil {
		return "", err
	}
	if sweep.role == "builder" {
		return s.selectRoleModel(ctx, settings, sweep.role, provider, explicit, preferred, nil)
	}
	sweep.service = s
	return sweep.selectModel(ctx, settings, provider, explicit, preferred, nil)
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
		if err != nil || !s.currentRoleProfile(ctx, provider, profile) {
			return "", &roleModelError{role: "builder", detail: provider + " has not passed its check"}
		}
		if preferred == "" && t.HasOwnerWorker() {
			preferred = profile.DefaultModel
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
				if !providers.ContainsModel(provider, allowed, route.Model) {
					return "", &roleModelError{role: "builder", detail: provider + " did not confirm " + route.Model}
				}
				allowed = []string{route.Model}
				preferred = route.Model
			}
		}
	}
	if t.HasOwnerWorker() {
		return s.ownerBuilderModel(ctx, settings, provider, firstNonEmpty(explicit, preferred), allowed)
	}
	id, err := s.selectRoleModel(ctx, settings, "builder", provider, explicit, preferred, allowed)
	if err == nil && explicit == "" && providers.SameModel(provider, id, preferred) && (allowed == nil || providers.ContainsModel(provider, allowed, preferred)) {
		id = preferred
	}
	return id, err
}

// An owner-selected worker may use its default even when the catalog
// cannot confirm its strength. Keep the approved route and quota checks.
func (s *MarshalService) ownerBuilderModel(ctx context.Context, settings marshal.Settings, provider, id string, allowed []string) (string, error) {
	if !settings.ProviderEnabled(provider) {
		return "", &ProviderDisabledError{Provider: provider}
	}
	if id == "" {
		if catalog, err := s.workerCatalog(ctx, provider); err == nil {
			id = catalog.Default
		}
	}
	if id == "" && allowed == nil {
		// Keep quota admission and launch on the same model family.
		return usage.UsedModel(provider, ""), nil
	}
	return s.selectRoleModel(ctx, settings, "builder", provider, id, "", allowed)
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
	cli, err := s.strongRoleCLI(ctx, settings, "architecture drafter", MarshalPickOrder())
	if err == nil {
		cli.Dir = s.Repository
		cli.ProjectContext = r.MarshalArchitectureDiscoveryContext
	}
	return cli, err
}

func (s *MarshalService) strongRoleCLI(ctx context.Context, settings marshal.Settings, role string, order []string) (*MarshalCLI, error) {
	var reasons []string
	selection := roleSelection{service: s, role: role}
	for _, candidate := range order {
		cli := s.knowledgeRoleCLI(candidate, "")
		explicit := cli.ownerTurnModel(ctx)
		id, err := selection.selectModel(ctx, settings, candidate, explicit, "", nil)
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

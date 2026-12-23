//go:build !governed

package app

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/Zen1th53/marshal/internal/constitution"
	"github.com/Zen1th53/marshal/internal/goalintake"
	"github.com/Zen1th53/marshal/internal/marshal"
	"github.com/Zen1th53/marshal/internal/model"
	"github.com/Zen1th53/marshal/internal/plan"
	"github.com/Zen1th53/marshal/internal/projectcontext"
	"github.com/Zen1th53/marshal/internal/projectid"
)

// PrepareNativeMarshalDraft replaces model-supplied planning identity with a
// Process 04 plan derived from the active Goal and current probed harnesses.
// It does not write state; the caller commits the plan and reviewable run in
// the one-shot native planning-read transaction.
func (r *Runtime) PrepareNativeMarshalDraft(ctx context.Context, sessionID string, draft MarshalDraft, modes ...plan.Mode) (MarshalDraft, error) {
	if r == nil || r.store == nil {
		return MarshalDraft{}, model.ErrUnavailable
	}
	goal, err := r.store.GetActiveGoalContract(ctx, sessionID)
	if err != nil {
		return MarshalDraft{}, err
	}
	assessment, err := assessmentFromGoal(goal.Assessment)
	if err != nil {
		return MarshalDraft{}, err
	}
	mode := plan.ModeStandard
	if len(modes) > 0 {
		if len(modes) != 1 || modes[0] != plan.ModeStandard && modes[0] != plan.ModeUltra {
			return MarshalDraft{}, fmt.Errorf("%w: invalid native Marshal planning mode", model.ErrInvalid)
		}
		mode = modes[0]
	}
	packet, err := r.acceptedArchitectureContext(ctx, r.layout.Root)
	if err != nil {
		return MarshalDraft{}, err
	}
	if named, ok := workerNamedInGoal(goal); ok {
		choice, err := r.checkGoalWorker(ctx, r.Marshal(), named, marshal.Governed)
		if err != nil {
			return MarshalDraft{}, err
		}
		draft.Tasks = append([]marshal.Task(nil), draft.Tasks...)
		bindGoalWorker(draft.Tasks, choice)
	} else if len(draft.Tasks) > 0 {
		settings := r.Marshal().projectSettingsSnapshot(ctx, marshal.DefaultSettings())
		r.EnsurePlannerWorkers(ctx, draft.Tasks[0].Worker, settings)
	}
	keepOwnerOnlyModels(&draft, goal.DesiredOutcome, goal.OriginalRequest)
	ownerLines, err := applyOwnerBuilders(&draft, packet)
	if err != nil {
		return MarshalDraft{}, err
	}
	request := CreatePlanRequest{SessionID: sessionID, ProjectID: projectid.ID(r.ProjectIdentity()),
		Assessment: assessment, Tasks: draft.Plan.Tasks, Mode: mode,
		Scope: append([]string(nil), goal.Scope...), Checks: draft.Plan.Checks,
		TaskProviders: make(map[string]string, len(draft.Tasks)),
		taskModels:    make(map[string]string)}
	reassignments, err := r.prepareWorkerReassignments(ctx, &draft)
	if err != nil {
		return MarshalDraft{}, err
	}
	service := r.Marshal()
	settings, err := service.reviewSettings(ctx)
	if err != nil {
		return MarshalDraft{}, err
	}
	seen := make(map[string]bool, len(draft.Tasks))
	for i, task := range draft.Tasks {
		if task.Mode != "governed" {
			return MarshalDraft{}, fmt.Errorf("%w: native Marshal plan requires governed workers for every task", model.ErrInvalid)
		}
		provider := normalizeProvider(task.Worker)
		if provider == "" || len(task.Criteria) != 1 {
			return MarshalDraft{}, fmt.Errorf("%w: task %s requires an exact provider and one criterion for checks", model.ErrInvalid, task.PlanTaskID)
		}
		id, selected, spent, err := service.selectDraftBuilder(ctx, settings, task)
		if err != nil {
			return MarshalDraft{}, err
		}
		if spent != "" {
			draft.workerNotes = append(draft.workerNotes, ModelMovedActivity(selected, spent, id, marshal.LimitAsk{Stage: "build"}.Step(task.PlanTaskID)))
		}
		if selected != provider {
			reassignments = append(reassignments, WorkerReassignment{
				Task: task.PlanTaskID, RequestedProvider: provider, RequestedModel: draft.Plan.Routes[task.PlanTaskID].Model,
				SelectedProvider: selected, SelectedModel: id, Reason: "the proposed provider has no eligible builder model",
			})
			provider = selected
			draft.Tasks[i].Worker = selected
		}
		request.TaskProviders[task.PlanTaskID] = provider
		request.taskModels[task.PlanTaskID] = id
		if seen[provider] {
			continue
		}
		seen[provider] = true
		profile, installed, e := r.currentHarnessProfileForModel(ctx, provider, id, false)
		if e != nil {
			if installed != "" {
				// Name the retry, as every other self-verify refusal does.
				e = selfVerifyFailed(provider, installed, id, e)
			}
			return MarshalDraft{}, fmt.Errorf("%w: %v", model.ErrInvalid, e)
		}
		profile.DefaultModel = id
		capacity := goalintake.UnknownCapacity(provider, true)
		request.Candidates = append(request.Candidates, goalintake.Candidate{Provider: provider, Model: profile.DefaultModel, Capacity: capacity, Governance: constitution.GovernanceVerified})
		request.HarnessCandidates = append(request.HarnessCandidates, plan.HarnessCandidate{Profile: *profile, InstalledVersion: installed, Provider: provider, Capacity: capacity})
	}
	built, err := r.Plans().Build(ctx, request)
	if err != nil {
		return MarshalDraft{}, err
	}
	if blockers := planExecutionBlockers(built); built.State != plan.StateReady || len(blockers) != 0 {
		return MarshalDraft{}, fmt.Errorf("%w: Process 04 plan is not ready (state %s): %s", plan.ErrPlanInvalid, built.State, strings.Join(planBlockerReport(built.BlockedBy, blockers), "; "))
	}
	if built.RequiredProjectContract == nil {
		settings, err := r.store.GetMarshalSettings(ctx, r.ProjectID())
		if err != nil {
			return MarshalDraft{}, err
		}
		if settings.Value.EffectiveWorkMode() != marshal.WorkModeAuto {
			return MarshalDraft{}, projectcontext.ErrReviewPending
		}
		built.ArchitectureAtDelivery = true
	}
	// RevisionReason is part of the plan persisted atomically with the run.
	// Preparing a draft must never publish a committed reassignment event.
	for _, line := range ownerLines {
		built.RevisionReason += line + "\n"
	}
	for _, decision := range reassignments {
		decision.SelectedModel = built.Routes[decision.Task].Model
		built.RevisionReason += decision.String() + "\n"
	}
	if warnings := DraftFileScopeWarnings(draft.Tasks); len(warnings) > 0 {
		built.MarshalWarnings = append(built.MarshalWarnings, warnings...)
	}
	draft.Plan = built
	return draft, nil
}

// prepareWorkerReassignments keeps a plan moving when a planned worker
// provider has no current verified harness (for example its quota is spent
// and verification failed): Extreme never waits for the owner to re-verify.
// Each such task moves to the next verified provider in workerFallbackOrder;
// the independent review still runs in a fresh session, on another provider
// when one is free, chosen by the runtime at review time. Every move travels in the draft plan until import.
// With no verified alternative the task keeps its worker and plan import
// refuses as before.
// WorkerReassignment preserves the requested and selected identities for import.
// The plan ID/version and task ID correlate this reason with the imported run.
type WorkerReassignment struct {
	Task, RequestedProvider, RequestedModel, SelectedProvider, SelectedModel, Reason string
}

func (d WorkerReassignment) String() string {
	return fmt.Sprintf("task %q worker reassigned: requested provider=%q model=%q; selected provider=%q model=%q; reason=%q", d.Task, d.RequestedProvider, d.RequestedModel, d.SelectedProvider, d.SelectedModel, d.Reason)
}

func (r *Runtime) prepareWorkerReassignments(ctx context.Context, draft *MarshalDraft) ([]WorkerReassignment, error) {
	var decisions []WorkerReassignment
	// Own the task slice: a failed preparation must not mutate the caller's draft.
	draft.Tasks = append([]marshal.Task(nil), draft.Tasks...)
	// A usage limit is no reason here: below, only Auto moves the task for it,
	// and says so.
	now := time.Now()
	limited := func(provider string) bool { return providerHealth.usageLimited(provider, now) }
	err := reassignDraftWorkers(draft, limited, func(provider string) bool { return r.currentVerifiedWorker(ctx, provider) }, func(task, from, to string) error {
		profile, err := r.store.GetHarnessProfile(ctx, marshalHarnessName(to))
		if err != nil {
			return err
		}
		reason := r.workerIneligibilityReason(ctx, from)
		requested := from
		for _, original := range draft.Tasks {
			if original.PlanTaskID == task {
				requested = original.Worker
				break
			}
		}
		decisions = append(decisions, WorkerReassignment{Task: task, RequestedProvider: requested, RequestedModel: draft.Plan.Routes[task].Model, SelectedProvider: to, SelectedModel: profile.DefaultModel, Reason: reason})
		return nil
	})
	if err != nil {
		return decisions, err
	}
	// In Auto a provider Marshal knows is out of limit never gets a task while
	// another installed provider has limit left. In Manual the task keeps its
	// provider and its build asks the owner.
	settings, err := r.Marshal().reviewSettings(ctx)
	if err != nil || settings.EffectiveWorkMode() == marshal.WorkModeManual {
		return decisions, err
	}
	installed := installedMarshalProviders()
	err = reassignLimitedDraftWorkers(draft, func(provider string) bool { return r.workerOutOfLimit(provider, now) }, func(provider string) bool {
		return slices.Contains(installed, provider) && (provider != "agy" || privateAGYEnabled())
	}, func(task, from, to string) error {
		reason := from + " has no limit left"
		if limited(from) {
			reason = r.workerIneligibilityReason(ctx, from)
		}
		decisions = append(decisions, WorkerReassignment{Task: task, RequestedProvider: from, RequestedModel: draft.Plan.Routes[task].Model, SelectedProvider: to, Reason: reason})
		draft.workerNotes = append(draft.workerNotes, buildMovedActivity(from, to, task))
		return nil
	})
	return decisions, err
}

// selectDraftBuilder returns the model, the provider and, when a limit decided
// the model in Auto, the model without limit. In Manual a model without limit
// stays the task's model: its build asks the owner.
func (s *MarshalService) selectDraftBuilder(ctx context.Context, settings marshal.Settings, task marshal.Task) (string, string, string, error) {
	first := normalizeProvider(task.Worker)
	order := []string{first}
	if !task.HasOwnerWorker() {
		for _, candidate := range GetEffectiveFailoverOrder(settings) {
			if candidate != first && (candidate != "agy" || privateAGYEnabled()) {
				order = append(order, candidate)
			}
		}
	}
	var rejected []string
	for _, provider := range order {
		task.Worker = provider
		choice := s.dispatchWorkerChoice(ctx, settings, task)
		explicit := explicitWorkerModel(task, settings, choice)
		preferred := ""
		if choice != nil {
			preferred = choice.ModelArg
		}
		if task.HasOwnerWorker() {
			id, err := s.ownerBuilderModel(ctx, settings, provider, firstNonEmpty(explicit, preferred), nil)
			return id, provider, "", err
		}
		watched, note := watchModelLimit(ctx)
		id, err := s.selectRoleModel(watched, settings, "builder", provider, explicit, preferred, nil)
		if note.model != "" && settings.EffectiveWorkMode() == marshal.WorkModeManual {
			return note.model, provider, "", nil
		}
		if err == nil {
			return id, provider, note.left(provider, id), nil
		}
		if explicit != "" {
			return "", "", "", err
		}
		var refusal *roleModelError
		if errors.As(err, &refusal) {
			rejected = append(rejected, refusal.detail)
		} else {
			rejected = append(rejected, reviewErrorText(err))
		}
	}
	return "", "", "", &roleModelError{role: "builder", detail: strings.Join(rejected, "; ")}
}

func assessmentFromGoal(saved map[string]string) (goalintake.Assessment, error) {
	var a goalintake.Assessment
	fields := map[string]*goalintake.Level{
		"complexity": &a.Complexity, "ambiguity": &a.Ambiguity,
		"blast_radius": &a.BlastRadius, "privilege": &a.Privilege,
		"reversibility": &a.Reversibility, "external_effects": &a.ExternalEffects,
		"data_sensitivity": &a.DataSensitivity, "dependency_depth": &a.DependencyDepth,
		"verification_difficulty": &a.VerificationDifficulty,
		"operational_criticality": &a.OperationalCriticality,
	}
	for name, destination := range fields {
		level := goalintake.Level(saved[name])
		switch level {
		case goalintake.LevelNone, goalintake.LevelLow, goalintake.LevelMed, goalintake.LevelHigh, goalintake.LevelUnknown:
			*destination = level
		default:
			return a, fmt.Errorf("%w: active Goal lacks canonical %s assessment; confirm Goal again", model.ErrInvalid, name)
		}
	}
	return a, nil
}

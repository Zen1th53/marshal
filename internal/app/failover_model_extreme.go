//go:build !governed

package app

import (
	"context"
	"time"

	"github.com/Zen1th53/marshal/internal/adapter/providers"
	"github.com/Zen1th53/marshal/internal/marshal"
	"github.com/Zen1th53/marshal/internal/model"
	"github.com/Zen1th53/marshal/internal/usage"
)

// Per-model limits at dispatch. agy reports one limit per model family: its
// "Claude and GPT" family can be spent while its "Gemini" family has nearly
// all of its limit left. The provider's worst window (QuotaLeft) then says
// 0%, and treating that as the whole provider kept every agy task waiting,
// Gemini ones included. When the limits reader knows the limits of the
// model a task runs on (ModelQuotaLeft), those decide: the task's model out
// keeps that task off the provider; the provider stays usable for its other
// models. A model the reader cannot place keeps the provider-level rule.

// candidateModel is the model worker would run a task on when the plan names
// none for it: the one its current verified profile chooses; "" unknown.
func (s *MarshalService) candidateModel(ctx context.Context, worker string, now time.Time) string {
	if s.Store == nil {
		return ""
	}
	m, _ := flexibleWorkerModel(ctx, s.Store, worker, "", now)
	return m
}

// dispatchModel resolves the model and the effort together so the same model
// can be used for the quota decision and the launch request.
func (s *MarshalService) dispatchModel(ctx context.Context, run marshal.Run, t marshal.Task, policy marshal.Settings, now time.Time) providerDispatch {
	if !policy.ProviderEnabled(t.Worker) {
		return providerDispatch{}
	}
	admission := s.preferredDispatchModel(ctx, run, t, policy, now)
	if s.runtime != nil || providerHealthKey(t.Worker) != "agy" {
		return admission
	}
	candidates := s.agyWorkerCandidates(ctx, t, now)
	admission, _ = s.runtime.agyWorkerDispatch(t, admission, candidates, now)
	return admission
}

func (s *MarshalService) agyWorkerCandidates(ctx context.Context, t marshal.Task, now time.Time) []string {
	if t.Mode == marshal.Native {
		return nil
	}
	if s.Store == nil {
		return []string{}
	}
	return verifiedAgyModels(ctx, s.Store, now)
}

func verifiedAgyModels(ctx context.Context, store harnessProfileReader, now time.Time) []string {
	candidates := []string{}
	if store == nil {
		return candidates
	}
	profile, _ := store.GetHarnessProfile(ctx, "antigravity")
	if !verifiedModelProfile(profile, now) {
		return candidates
	}
	for _, id := range profile.SupportedModels {
		if !modelLimited("agy", id, now) && validatePrivateAGYModel("agy", id) == nil {
			candidates = append(candidates, id)
		}
	}
	return candidates
}

func verifiedModelProfile(profile *model.HarnessProfile, now time.Time) bool {
	return profile != nil && profile.ProbeEvidenceID != "" && !profile.ExpiresAt.IsZero() && profile.IsFresh(now) && profile.Validate() == nil
}

func (s *MarshalService) preferredDispatchModel(ctx context.Context, run marshal.Run, t marshal.Task, policy marshal.Settings, now time.Time) providerDispatch {
	choice := s.dispatchWorkerChoice(ctx, policy, t)
	planned := ""
	if s.Store != nil {
		if p, err := s.Store.GetPlan(ctx, run.PlanID, run.PlanVersion); err == nil {
			if route, ok := p.Routes[t.PlanTaskID]; ok && marshalHarnessName(route.Provider) == marshalHarnessName(t.Worker) {
				planned = route.Model
			}
		}
	}
	// The plan took the model from Settings when it was made. Where it names
	// another one by now, the built-in default does not replace it.
	keepPlanned := planned != "" && t.Mode == marshal.Governed && choice != nil && t.WorkerChoiceFor(t.Worker) == nil &&
		!policy.HasWorkerModelDefault(t.Worker) && !providers.SameModel(marshal.WorkerProviderID(t.Worker), planned, choice.ModelArg)
	if !keepPlanned && choice != nil && (choice.ModelArg != "" || t.Mode == marshal.Native && choice.EffortArg != "") {
		return providerDispatch{model: choice.ModelArg, choice: choice}
	}
	if planned != "" {
		return providerDispatch{model: planned, choice: choice}
	}
	model := s.candidateModel(ctx, t.Worker, now)
	return providerDispatch{model: model, choice: choice}
}

func (s *MarshalService) taskModel(ctx context.Context, run marshal.Run, t marshal.Task, now time.Time) string {
	settings := s.projectSettingsSnapshot(ctx, run.Settings)
	admission := s.dispatchModel(ctx, run, t, settings, now)
	if s.runtime != nil && t.ImportedResult == nil && settings.ProviderEnabled(t.Worker) {
		if id, err := s.workerRoleModel(ctx, run, t, settings, admission); err == nil {
			return id
		}
	}
	return admission.model
}

// routingQuota is the reading for the model dispatch would actually run.
// An unreported model-specific bucket cannot inherit another model's room.
func (s *MarshalService) routingQuota(provider, model string) (int, bool) {
	if model != "" && s.ModelQuotaLeft != nil {
		if left, known, scoped := s.ModelQuotaLeft(provider, model); known || scoped {
			return left, known
		}
	}
	if providerHealthKey(provider) == "agy" {
		now := s.clock()
		return s.runtime.agyQuota(now).UsedLeft(model, now)
	}
	if s.QuotaLeft == nil {
		return 0, false
	}
	return s.QuotaLeft(provider)
}

// markKnownEmptyFor is markKnownEmpty for the model a task runs on. When the
// limits reader knows that model's limits they decide: a model with none
// left is kept out of use until defaultCooldown (the provider's other
// models stay usable) and out is true; a model with limit left marks
// nothing. Otherwise the provider-level rule applies and out is false.
func (s *MarshalService) markKnownEmptyFor(provider, model string, now time.Time) (out bool) {
	s.runtime.askCodexSwitchForDispatch(provider, model, now)
	if providerHealthKey(provider) == "agy" {
		q := s.runtime.agyQuota(now)
		if !agyModelAvailable(q, model, now) {
			if !modelLimited(provider, model, now) {
				until := now.Add(defaultCooldown)
				if win, known := q.ModelBindingAt(model, now); known && win.LeftPercent == 0 {
					until = win.ResetsAt
					// Both a short and a weekly window can be spent.
					windows, _ := q.ModelWindows(model)
					for _, w := range windows {
						if w.Known() && w.LeftPercent == 0 && w.ResetsAt.After(until) {
							until = w.ResetsAt
						}
					}
				}
				markModelLimited(provider, model, "no limit left for "+model, until)
			}
			return true
		}
	}
	if model != "" && s.ModelQuotaLeft != nil {
		left, known, scoped := s.ModelQuotaLeft(provider, model)
		if known {
			if left > 0 {
				return modelLimited(provider, model, now)
			}
			if !modelLimited(provider, model, now) {
				markModelLimited(provider, model, "no limit left for "+model, now.Add(defaultCooldown))
			}
			return true
		}
		if scoped {
			return false
		}
	}
	s.markKnownEmpty(provider, now)
	return false
}

func (r *Runtime) askCodexSwitchForDispatch(provider, model string, now time.Time) {
	if r != nil && providerHealthKey(provider) == "codex" {
		r.pollingService.Load().AskCodexSwitchForModel(model, now)
	}
}

// modelOutUntil is when a model kept out by markKnownEmptyFor or a limit
// is usable again; zero when it is not out.
func modelOutUntil(provider, model string) time.Time {
	until, _, _ := providerHealth.CooldownUntil(modelHealthKey(provider, model))
	return until
}

// usedModel is the model whose limits decide whether provider is out of
// limit for a task: model when it is known, else the model of the one group
// Marshal runs on a provider with per-family limits (agy: Gemini). Without
// it an agy task whose model was unknown (agy not checked yet) read agy's
// worst window, so a spent "Claude and GPT" group moved the task away
// although the Gemini group it would run on had limit left.
func usedModel(provider, model string) string {
	return usage.UsedModel(providerHealthKey(provider), model)
}

// providerCoolingFor reports whether provider's provider-wide cooldown keeps
// a task that runs on model off it at now. A cooldown recorded after one
// model group's limit does not when a current limits reading taken after it
// shows limit left in the group of model (ModelRoomSince: agy at its Claude
// and GPT limit with Gemini read at 36% afterwards still runs Gemini). A
// reading from before the limit, or none, keeps the cooldown. A cooldown of
// the model itself (modelLimited) is not decided here.
func (s *MarshalService) providerCoolingFor(provider, model string, now time.Time) bool {
	if !isProviderUnavailable(provider, now) {
		return false
	}
	at := providerHealth.MarkedAt(provider)
	if providerHealthKey(provider) == "agy" && usage.FamilyRoomAfter(s.runtime.agyQuota(now), model, at, now) {
		return false
	}
	return !(model != "" && s.ModelRoomSince != nil && s.ModelRoomSince(provider, model, at))
}

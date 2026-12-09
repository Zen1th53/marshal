package app

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/Zen1th53/marshal/internal/adapter/claude"
	"github.com/Zen1th53/marshal/internal/adapter/providers"
	"github.com/Zen1th53/marshal/internal/marshal"
	"github.com/Zen1th53/marshal/internal/model"
	"github.com/Zen1th53/marshal/internal/project"
	"github.com/Zen1th53/marshal/internal/worker"
)

// A task's worker runs with a model and an effort (marshal.WorkerChoice).
// The owner names them for one task (/marshal reassign <task> <provider>
// [model] [effort], a chat order that names its worker); what he leaves out
// takes his default for the provider. Every name is checked against what
// the installed CLI offers: one it does not offer is refused with the
// allowed values. For a native task without a named model, dispatch uses the
// provider default when it can resolve it, then the planned or profiled model.

// installedWorkerModels asks the installed CLI of provider which models and
// efforts it offers. Claude Code is asked through its --help, which starts
// no session; the others through their model list. Answers are reused for
// providerModelsTTL.
func installedWorkerModels(ctx context.Context, provider string) (providers.Catalog, error) {
	p, ok := providers.Get(provider)
	if !ok {
		return providers.Catalog{}, fmt.Errorf("%w: %s", providers.ErrUnknownProvider, provider)
	}
	binary, err := project.FindBinary(p.Spec().Binary)
	if err != nil {
		return providers.Catalog{}, fmt.Errorf("%w: %s binary not found", model.ErrUnavailable, p.Spec().Binary)
	}
	runner := worker.New(nativeModelListTimeout, 2*time.Second, 8<<20)
	if p.Spec().ID != "claude" {
		return cachedProviderModels(ctx, p, binary, runner)
	}
	key := "claude-help\x00" + binary
	providerModelsCache.Lock()
	row, hit := providerModelsCache.rows[key]
	providerModelsCache.Unlock()
	if hit && time.Since(row.at) < providerModelsTTL {
		return copyProviderCatalog(row.catalog), nil
	}
	aliases, efforts, err := claude.HelpModels(ctx, binary, runner)
	if err != nil {
		return providers.Catalog{}, err
	}
	var catalog providers.Catalog
	for _, alias := range aliases {
		catalog.Models = append(catalog.Models, providers.Model{ID: alias, Name: alias, Efforts: slices.Clone(efforts)})
	}
	providerModelsCache.Lock()
	providerModelsCache.rows[key] = providerModelsRow{at: time.Now(), catalog: copyProviderCatalog(catalog)}
	providerModelsCache.Unlock()
	return catalog, nil
}

// workerCatalog is what provider's installed CLI offers, through the
// service's WorkerModels source.
func (s *MarshalService) workerCatalog(ctx context.Context, provider string) (providers.Catalog, error) {
	if s == nil || s.WorkerModels == nil {
		return providers.Catalog{}, fmt.Errorf("%w: the models of %s cannot be listed here", model.ErrUnavailable, provider)
	}
	return s.WorkerModels(ctx, marshal.WorkerProviderID(provider))
}

// ResolveWorkerChoice checks a named model and effort for provider against
// what its installed CLI offers and returns the choice with the exact
// values the CLI takes. With neither named it returns nil. When the CLI
// cannot be asked, a named model or effort is refused, never assumed.
func (s *MarshalService) ResolveWorkerChoice(ctx context.Context, provider, modelName, effort string) (*marshal.WorkerChoice, error) {
	modelName, effort = strings.TrimSpace(modelName), strings.ToLower(strings.TrimSpace(effort))
	return s.resolveListedWorkerChoice(ctx, provider, modelName, effort, modelName != "")
}

func (s *MarshalService) resolveListedWorkerChoice(ctx context.Context, provider, modelName, effort string, namedModel bool) (*marshal.WorkerChoice, error) {
	if modelName == "" && effort == "" {
		return nil, nil
	}
	id := marshal.WorkerProviderID(provider)
	catalog, err := s.workerCatalog(ctx, id)
	if err != nil {
		return nil, fmt.Errorf("%s could not say which models it offers, so %s was not set: %w", id, marshal.WorkerWords("", modelName, effort), err)
	}
	choice, err := resolveWorkerChoice(id, catalog, modelName, effort, namedModel)
	if err != nil {
		return nil, err
	}
	return &choice, nil
}

// resolveWorkerChoice is the one rule that turns a model and an effort into
// what provider's CLI takes. A model is offered under its exact ID or name.
// An effort is one the model advertises; for a provider whose model names
// carry the effort ("<model>-<effort>"), the two name that one model.
func resolveWorkerChoice(provider string, catalog providers.Catalog, modelName, effort string, namedModel bool) (marshal.WorkerChoice, error) {
	choice := marshal.WorkerChoice{Provider: provider, Model: modelName, Effort: effort}
	find := func(name string) (providers.Model, bool) {
		for _, m := range catalog.Models {
			if m.ID == name {
				return m, true
			}
		}
		for _, m := range catalog.Models {
			if strings.EqualFold(m.ID, name) || (m.Name != "" && strings.EqualFold(m.Name, name)) {
				return m, true
			}
		}
		return providers.Model{}, false
	}
	var ids []string
	for _, m := range catalog.Models {
		ids = append(ids, m.ID)
	}
	if modelName == "" {
		// An effort alone goes to the model the provider itself runs.
		var known []string
		for _, m := range catalog.Models {
			if catalog.Default != "" && m.ID != catalog.Default {
				continue
			}
			for _, e := range m.Efforts {
				if !slices.Contains(known, e) {
					known = append(known, e)
				}
			}
		}
		if !slices.Contains(known, effort) {
			return choice, unknownWorkerEffort(provider, "", effort, known)
		}
		choice.EffortArg = effort
		return choice, nil
	}
	m, offered := find(modelName)
	if !offered && provider == "claude" && strings.EqualFold(modelName, "sonnet-5.5") {
		m, offered = find("claude-sonnet-5-5")
		if !offered && namedModel {
			// Claude accepts a full model ID when the owner explicitly asks
			// for this version. Implicit defaults need an advertised model.
			if sonnet, ok := find("sonnet"); ok {
				m, offered = providers.Model{ID: "claude-sonnet-5-5", Efforts: sonnet.Efforts}, true
			}
		}
	}
	if !offered {
		variant := effort
		if provider == "agy" && variant == "" {
			variant = "high"
		}
		if joined, ok := find(modelName + "-" + variant); ok && variant != "" {
			choice.ModelArg, choice.Effort = joined.ID, variant
			return choice, nil
		}
		if len(ids) == 0 {
			return choice, fmt.Errorf("%w: %s lists no models, so model %q cannot be checked and was not set", model.ErrInvalid, provider, modelName)
		}
		return choice, fmt.Errorf("%w: %s does not offer model %q; it offers: %s", model.ErrInvalid, provider, modelName, strings.Join(ids, ", "))
	}
	choice.ModelArg = m.ID
	if effort == "" {
		return choice, nil
	}
	if slices.Contains(m.Efforts, effort) {
		choice.EffortArg = effort
		return choice, nil
	}
	if joined, ok := find(m.ID + "-" + effort); ok {
		choice.ModelArg = joined.ID
		return choice, nil
	}
	known := slices.Clone(m.Efforts)
	for _, id := range ids {
		if suffix, ok := strings.CutPrefix(id, m.ID+"-"); ok && suffix != "" && !strings.Contains(suffix, "-") && !slices.Contains(known, suffix) {
			known = append(known, suffix)
		}
	}
	return choice, unknownWorkerEffort(provider, m.ID, effort, known)
}

func unknownWorkerEffort(provider, modelID, effort string, known []string) error {
	what := provider
	if modelID != "" {
		what += " " + modelID
	}
	if len(known) == 0 {
		return fmt.Errorf("%w: %s has no effort setting, so effort %q was not set; name the model alone", model.ErrInvalid, what, effort)
	}
	return fmt.Errorf("%w: %s does not know effort %q; it knows: %s", model.ErrInvalid, what, effort, strings.Join(known, ", "))
}

// defaultWorkerChoice is the owner's default model and effort for provider
// (settings <provider>-worker-model and <provider>-worker-effort), as far as
// the installed CLI offers them. A default the CLI does not offer, or one
// that cannot be checked, is not passed: the provider's own choice applies.
// nil means no default applies.
func (s *MarshalService) defaultWorkerChoice(ctx context.Context, settings marshal.Settings, provider string) *marshal.WorkerChoice {
	id := marshal.WorkerProviderID(provider)
	modelName, effort := settings.WorkerDefault(id)
	if modelName == "" && effort == "" {
		return nil
	}
	catalog, err := s.workerCatalog(ctx, id)
	if err != nil {
		return nil
	}
	for _, try := range [][2]string{{modelName, effort}, {modelName, ""}, {"", effort}} {
		if try[0] == "" && try[1] == "" {
			continue
		}
		if choice, err := resolveWorkerChoice(id, catalog, try[0], try[1], false); err == nil {
			choice.ByDefault = true
			return &choice
		}
	}
	return nil
}

// ownerWorkerChoice is the model and effort of a worker the owner named for
// a task. What the owner named is checked and refused when the provider
// does not offer it. What the owner left out comes from his default for the
// provider, as far as the provider offers it. nil means neither applies and
// the provider's own choice runs.
func (s *MarshalService) ownerWorkerChoice(ctx context.Context, provider, modelName, effort string) (*marshal.WorkerChoice, error) {
	modelName, effort = strings.TrimSpace(modelName), strings.ToLower(strings.TrimSpace(effort))
	settings := s.projectSettingsSnapshot(ctx, marshal.DefaultSettings())
	if modelName == "" && effort == "" {
		return s.defaultWorkerChoice(ctx, settings, provider), nil
	}
	// The part left out takes the owner's default when the provider offers
	// it together with the part that was named.
	defaultModel, defaultEffort := settings.WorkerDefault(provider)
	filled := [2]string{modelName, effort}
	if modelName == "" {
		filled[0] = defaultModel
	}
	if effort == "" {
		filled[1] = defaultEffort
	}
	if filled != [2]string{modelName, effort} {
		if both, err := s.resolveListedWorkerChoice(ctx, provider, filled[0], filled[1], modelName != ""); err == nil && both != nil {
			return both, nil
		}
	}
	return s.ResolveWorkerChoice(ctx, provider, modelName, effort)
}

// dispatchWorkerChoice keeps a task's own selection, filling any missing
// model from the owner's default. Governed tasks use their approved binding.
func (s *MarshalService) dispatchWorkerChoice(ctx context.Context, policy marshal.Settings, t marshal.Task) *marshal.WorkerChoice {
	if t.Mode != marshal.Native {
		return nil
	}
	choice := t.WorkerChoiceFor(t.Worker)
	if choice != nil && choice.ModelArg != "" {
		return choice
	}
	defaults := s.defaultWorkerChoice(ctx, policy, t.Worker)
	if choice == nil {
		return defaults
	}
	if defaults != nil && defaults.ModelArg != "" {
		if combined, err := s.ResolveWorkerChoice(ctx, t.Worker, defaults.Model, choice.Effort); err == nil && combined != nil {
			return combined
		}
		// Keep the explicit effort as the launch argument.
		combined := *choice
		combined.Model, combined.ModelArg = defaults.Model, defaults.ModelArg
		return &combined
	}
	return choice
}

// workerEffortArgs adds the task's effort to a native worker's command line
// in the provider's own words. The model travels in driver.Request.Model.
func workerEffortArgs(t marshal.Task, args []string) []string {
	c := t.WorkerChoiceFor(t.Worker)
	if c == nil || c.EffortArg == "" {
		return args
	}
	switch marshal.WorkerProviderID(t.Worker) {
	case "claude":
		return append([]string{"--effort", c.EffortArg}, args...)
	case "codex":
		if len(args) > 0 && args[0] == "exec" {
			return slices.Concat(args[:1], []string{"-c", `model_reasoning_effort="` + c.EffortArg + `"`}, args[1:])
		}
	}
	return args
}

// reassignTarget reads a reassignment's worker, "provider [model] [effort]",
// and checks a named model and effort against the provider's installed CLI.
// For the owner's reassignment (byOwner) the parts he left out take his
// default for the provider; the runtime's own reassignment names a provider
// alone and asks nothing.
func (s *MarshalService) reassignTarget(ctx context.Context, spec string, byOwner bool) (string, *marshal.WorkerChoice, error) {
	if strings.TrimSpace(spec) == "" {
		return "", nil, nil
	}
	provider, modelName, effort, err := marshal.ParseWorkerSpec(spec)
	if err != nil {
		return "", nil, err
	}
	if !byOwner {
		choice, err := s.ResolveWorkerChoice(ctx, provider, modelName, effort)
		return provider, choice, err
	}
	choice, err := s.ownerWorkerChoice(ctx, provider, modelName, effort)
	return provider, choice, err
}

// manualOrderChoice is the worker a chat order names: its provider, which
// must be one that can take the order here, and its model and effort,
// checked against that provider's installed CLI. An order that names only a
// model or an effort means the worker the order would go to anyway.
func (s *MarshalService) manualOrderChoice(ctx context.Context, order ManualOrder) (*marshal.WorkerChoice, error) {
	named := strings.TrimSpace(order.Provider)
	if named == "" && strings.TrimSpace(order.Model) == "" && strings.TrimSpace(order.Effort) == "" {
		return nil, nil
	}
	provider, workers := manualOrderWorker(s)
	if named != "" {
		provider = marshal.WorkerProviderID(named)
		settings := s.projectSettingsSnapshot(ctx, marshal.DefaultSettings())
		var allowed []string
		for _, name := range workers {
			if draftAssignableWorker(name) && settings.ProviderEnabled(name) && name == marshal.WorkerProviderID(name) {
				allowed = append(allowed, name)
			}
		}
		if !slices.Contains(allowed, provider) {
			return nil, fmt.Errorf("the order names worker %q, which cannot build here; name one of: %s", named, strings.Join(allowed, ", "))
		}
	}
	if provider == "" {
		return nil, errors.New("no worker is available for the order")
	}
	choice, err := s.ownerWorkerChoice(ctx, provider, order.Model, order.Effort)
	if err != nil {
		return nil, err
	}
	if choice == nil {
		choice = &marshal.WorkerChoice{Provider: provider}
	}
	return choice, nil
}

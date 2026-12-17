package app

import (
	"context"
	"errors"
	"fmt"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/Zen1th53/marshal/internal/adapter/claude"
	providerspec "github.com/Zen1th53/marshal/internal/adapter/provider"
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
			if providers.SameModel(provider,m.ID,name) || strings.EqualFold(m.ID, name) || (m.Name != "" && strings.EqualFold(m.Name, name)) {
				return m, true
			}
		}
		return providers.Model{}, false
	}
	var ids []string
	for _, m := range catalog.Models {
		ids = append(ids, m.ID)
	}
	if modelName == "" && catalog.Default != "" {
		resolved, err := resolveWorkerChoice(provider, catalog, catalog.Default, effort, false)
		resolved.Model = ""
		return resolved, err
	}
	if modelName == "" {
		// Without a reported default, the CLI selects its own model.
		var known []string
		for _, m := range catalog.Models {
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
	if settings.HasWorkerModelDefault(id) {
		if _, err := resolveWorkerChoice(id, catalog, modelName, effort, true); err != nil {
			if replacement := s.accountModel(id, modelName, catalog); replacement != modelName {
				if err := settings.SetWorkerDefaultModel(id, replacement); err != nil {
					return nil
				}
			}
		}
	}
	return listedDefaultWorkerChoice(settings, id, catalog)
}

func listedDefaultWorkerChoice(settings marshal.Settings, id string, catalog providers.Catalog) *marshal.WorkerChoice {
	modelName, effort := settings.WorkerDefault(id)
	for _, try := range [][2]string{{modelName, effort}, {modelName, ""}, {"", effort}} {
		if try[0] == "" && try[1] == "" {
			continue
		}
		if choice, err := resolveWorkerChoice(id, catalog, try[0], try[1], settings.HasWorkerModelDefault(id)); err == nil {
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

// dispatchWorkerChoice keeps the model and effort validated for this task.
func (s *MarshalService) dispatchWorkerChoice(ctx context.Context, policy marshal.Settings, t marshal.Task) *marshal.WorkerChoice {
	if choice := t.WorkerChoiceFor(t.Worker); choice != nil {
		return choice
	}
	if t.Mode == marshal.Native || policy.HasWorkerModelDefault(t.Worker) {
		return s.defaultWorkerChoice(ctx, policy, t.Worker)
	}
	return nil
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
			if providerspec.IsWorker(name) && settings.ProviderEnabled(name) {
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

// Only an explicit directive naming one worker choice binds the whole run.
// Lists and per-task choices stay with the planner.
const goalWorkerProvider = `(?:codex|claude(?:-code)?|opencode|agy|antigravity)`
const goalWorkerModel = `[a-z0-9](?:[a-z0-9_./:-]*[a-z0-9_/-])?`
const goalWorkerEffort = `(?:minimal|low|medium|high|xhigh|max|ultra)`
const goalWorkerSeparator = `(?:[ \t]+(?:and|or)[ \t]+|[ \t]*,[ \t]*(?:and[ \t]+)?)`
const goalWorkerName = `(?:opencode(?:-go)?/` + goalWorkerModel + `|` + goalWorkerProvider + `)`
const goalWorkerItem = goalWorkerName + `(?:[ \t]+` + goalWorkerModel + `){0,2}?`
const goalWorkerItems = goalWorkerItem + `(?:` + goalWorkerSeparator + goalWorkerItem + `)*`

var goalWorkerPattern = regexp.MustCompile(`(?i)\b(?:` +
	`(` + goalWorkerItems + `)[ \t]+(?:as (?:the |a )?)?(?:build )?workers?\b(?:[ \t]+(` + goalWorkerEffort + `)\b)?|` +
	`workers?(?:[ \t]*:[ \t]*|[ \t]+)((?:` + goalWorkerItem + goalWorkerSeparator + `)*` +
	goalWorkerName + `(?:[ \t]+` + goalWorkerModel + `)?(?:[ \t]+` + goalWorkerEffort + `)?))\b`)
var goalWorkerSpec = regexp.MustCompile(`(?i)^(` + goalWorkerName + `)(?:[ \t]+(` + goalWorkerModel + `))?(?:[ \t]+([a-z0-9][a-z0-9_-]*))?$`)
var goalWorkerProviderName = regexp.MustCompile(`(?i)^` + goalWorkerProvider + `$`)
var goalWorkerEffortName = regexp.MustCompile(`(?i)^` + goalWorkerEffort + `$`)
var goalWorkerList = regexp.MustCompile(`(?i)` + goalWorkerSeparator)
var goalWorkerExcluded = regexp.MustCompile(`(?i)(?:[-/]|(?:\b(?:do not|don['’]t|without|not|never)(?:[ \t]+(?:use|with|on))?|\b(?:where|when|that|which))[ \t]+)$`)

func goalWorkerChoice(text string) (marshal.WorkerChoice, bool) {
	choice, _ := explicitGoalWorker(text)
	return choice, choice.Provider != ""
}

// explicitGoalWorker also reports whether the owner named several choices,
// so callers can preserve a list instead of falling back to another field.
func explicitGoalWorker(text string) (marshal.WorkerChoice, bool) {
	var choice marshal.WorkerChoice
matches:
	for _, match := range goalWorkerPattern.FindAllStringSubmatchIndex(text, -1) {
		if goalWorkerExcluded.MatchString(text[:match[0]]) {
			continue
		}
		var specs, trailingEffort string
		directive := match[2] == -1
		if directive {
			specs = text[match[6]:match[7]]
		} else {
			specs = text[match[2]:match[3]]
			if match[4] != -1 {
				trailingEffort = strings.ToLower(text[match[4]:match[5]])
			}
		}
		var choices []marshal.WorkerChoice
		for _, spec := range goalWorkerList.Split(specs, -1) {
			parts := goalWorkerSpec.FindStringSubmatch(spec)
			if parts == nil {
				continue matches
			}
			modelName, effort := parts[2], strings.ToLower(parts[3])
			switch strings.ToLower(modelName) {
			case "for", "in", "on", "to", "then":
				if !directive {
					continue matches
				}
				modelName, effort = "", ""
			case "and", "or", "as", "build", "not", "without", "use",
				"codex", "claude", "claude-code", "opencode", "agy", "antigravity":
				continue matches
			}
			if effort == "" && goalWorkerEffortName.MatchString(modelName) {
				modelName, effort = "", strings.ToLower(modelName)
			}
			if effort == "" {
				effort = trailingEffort
			}
			if effort == "not" || effort == "without" || goalWorkerProviderName.MatchString(effort) {
				continue matches
			}
			provider := marshal.WorkerProviderID(parts[1])
			if strings.Contains(parts[1], "/") {
				provider, modelName = "opencode", parts[1]
			}
			choices = append(choices, marshal.WorkerChoice{Provider: provider, Model: modelName, Effort: effort})
		}
		for _, next := range choices {
			if choice.Provider != "" && choice != next {
				return marshal.WorkerChoice{}, true
			}
			choice = next
		}
	}
	return choice, choice.Provider != ""
}

// checkGoalWorker reuses the same capability probe as /provider check. The
// chosen model is verified before routing, and the project profile lets
// subsequent admission reuse that evidence.
func (r *Runtime) checkGoalWorker(ctx context.Context, s *MarshalService, named marshal.WorkerChoice, mode marshal.WorkerMode) (*marshal.WorkerChoice, error) {
	provider := named.Provider
	spec, known := providerspec.ByHarness(provider)
	if !known {
		return nil, fmt.Errorf("worker %s is unknown. Edit the goal to name an installed worker", provider)
	}
	if _, err := project.FindBinary(spec.Binary); err != nil {
		return nil, fmt.Errorf("worker %s is not installed or is missing from PATH. Install the %s CLI and reopen Marshal, or edit the goal to choose another worker", provider, spec.Binary)
	}
	settings := s.projectSettingsSnapshot(ctx, marshal.DefaultSettings())
	if !settings.ProviderEnabled(provider) {
		return nil, fmt.Errorf("worker %s is turned off in project settings. Run /marshal settings %s-enabled on, then try again", provider, provider)
	}
	if mode == marshal.Governed && (!draftAssignableWorker(provider) || provider == "agy" && !privateAGYEnabled()) {
		return nil, fmt.Errorf("worker %s does not support governed execution on this host. Edit the goal with /goal edit to choose a worker that supports governed execution here", provider)
	}
	retry := "/harness verify " + provider
	if named.Model != "" {
		retry += " " + named.Model
	}
	choice, err := s.ownerWorkerChoice(ctx, provider, named.Model, named.Effort)
	if err != nil {
		return nil, fmt.Errorf("%w. Use /goal edit to choose a model and effort the worker offers", err)
	}
	if choice == nil {
		choice = &marshal.WorkerChoice{Provider: provider}
	}
	explicit := ""
	if named.Model != "" || settings.HasWorkerModelDefault(provider) && choice.Model != "" {
		explicit = choice.ModelArg
	}
	id, err := s.ownerBuilderModel(ctx, settings, provider, choice.ModelArg, nil)
	if err != nil {
		return nil, err
	}
	if id != choice.ModelArg && choice.Effort != "" {
		resolved, err := s.ResolveWorkerChoice(ctx, provider, id, choice.Effort)
		if err != nil {
			return nil, fmt.Errorf("%w. Use /goal edit to choose an effort the model offers", err)
		}
		if resolved.ModelArg != id {
			id, err = s.ownerBuilderModel(ctx, settings, provider, resolved.ModelArg, []string{resolved.ModelArg})
			if err != nil {
				return nil, err
			}
		}
		choice.EffortArg = resolved.EffortArg
	}
	if _, _, err = r.currentHarnessProfileForModel(ctx, provider, id, mode == marshal.Native && provider == "agy" && !privateAGYEnabled()); err != nil {
		if IsSignInFailure(err.Error()) || r.ProviderCheckSnapshot(provider).Auth.Status == AuthStatusNotSignedIn {
			return nil, fmt.Errorf("worker %s is signed out: %s, then send the goal again, or run %s", provider, goalWorkerSignin(provider), retry)
		}
		return nil, fmt.Errorf("worker %s could not be checked: %w. After fixing the reported cause, send the goal again, or run %s", provider, err, retry)
	}
	if explicit == "" {
		choice.Model = ""
	}
	choice.ModelArg = id
	return choice, nil
}

func goalWorkerSignin(provider string) string {
	if provider == "opencode" {
		return "run opencode auth login"
	}
	return workerSigninInstruction(provider)
}

func workerNamedInGoal(goal model.GoalContract) (marshal.WorkerChoice, bool) {
	if choice, explicit := explicitGoalWorker(goal.DesiredOutcome); explicit {
		return choice, choice.Provider != ""
	}
	return goalWorkerChoice(goal.OriginalRequest)
}

func bindGoalWorker(tasks []marshal.Task, choice *marshal.WorkerChoice) {
	for i := range tasks {
		tasks[i].Worker, tasks[i].OwnerWorker, tasks[i].WorkerChoice = choice.Provider, choice.Provider, choice
	}
}

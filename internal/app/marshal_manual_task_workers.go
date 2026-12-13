package app

import (
	"context"
	"encoding/json"
	"fmt"
	"slices"
	"strings"

	"github.com/Zen1th53/marshal/internal/adapter/providers"
	"github.com/Zen1th53/marshal/internal/marshal"
)

// manualTaskWorkers shares the same catalog snapshot between the planner's
// prompt and the validation of its answer.
type manualTaskWorkers struct {
	names    []string
	catalogs map[string]providers.Catalog
	defaults map[string]*marshal.WorkerChoice
	fallback string
	bound    *marshal.WorkerChoice
}

func (m *MarshalCLI) manualWorkers(ctx context.Context, installed []string, bound *marshal.WorkerChoice) (*manualTaskWorkers, error) {
	settings := marshal.DefaultSettings()
	if m.service != nil && m.service.Store != nil {
		record, err := m.service.Store.GetMarshalSettings(ctx, m.service.ProjectID)
		if err != nil {
			return nil, err
		}
		settings = record.Value
	}
	w := &manualTaskWorkers{
		catalogs: make(map[string]providers.Catalog),
		defaults: make(map[string]*marshal.WorkerChoice),
		bound:    bound,
	}
	for _, provider := range installed {
		if !settings.ProviderEnabled(provider) || m.service != nil && m.service.SignedOut != nil && m.service.SignedOut(provider) {
			continue
		}
		if bound != nil && provider != bound.Provider {
			continue
		}
		w.names = append(w.names, provider)
		if w.fallback == "" || provider == m.Provider {
			w.fallback = provider
		}
		catalog, err := m.service.workerCatalog(ctx, provider)
		if err == nil {
			configured := listedDefaultWorkerChoice(settings, provider, catalog)
			catalog.Models = slices.DeleteFunc(catalog.Models, func(entry providers.Model) bool {
				ownerModel := configured != nil && settings.HasWorkerModelDefault(provider) && configured.ModelArg == entry.ID
				return !ownerModel && providers.StrongModelRejection(entry) != ""
			})
			w.catalogs[provider] = catalog
			w.defaults[provider] = listedDefaultWorkerChoice(settings, provider, catalog)
		}
	}
	return w, ctx.Err()
}

func (w *manualTaskWorkers) modelContract() string {
	type offer struct {
		Worker  string   `json:"worker"`
		Models  []string `json:"models"`
		Default string   `json:"configured_default,omitempty"`
	}
	var offers []offer
	for _, worker := range w.names {
		row := offer{Worker: worker, Models: []string{}}
		for _, m := range w.catalogs[worker].Models {
			row.Models = append(row.Models, m.ID)
		}
		if choice := w.defaults[worker]; choice != nil {
			row.Default = choice.ModelArg
		}
		offers = append(offers, row)
	}
	raw, _ := json.Marshal(offers)
	rule := "For each worker, use only the exact model names in this catalog or its configured default. Use an empty model and effort to let Marshal resolve the default. An empty catalog means leave both blank. "
	if w.bound != nil {
		rule += "The runtime has already resolved the owner's worker choice; leave model and effort blank. "
	} else {
		rule += "Use " + w.fallback + " as the default worker. "
	}
	return rule + "Worker model catalog: " + string(raw) + ". "
}

// resolve repairs only planner-supplied choices. Owner choices were checked
// separately, and are attached as owner choices after materialization.
func (w *manualTaskWorkers) resolve(provider, modelName, effort string) (*marshal.WorkerChoice, string) {
	if w.bound != nil {
		return w.bound, ""
	}
	modelName, effort = strings.TrimSpace(modelName), strings.ToLower(strings.TrimSpace(effort))
	fallback := w.defaults[provider]
	if modelName == "" && effort == "" {
		return fallback, ""
	}
	catalog := w.catalogs[provider]
	if fallback != nil && modelName != "" && modelName == fallback.ModelArg && (effort == "" || effort == fallback.Effort) {
		return fallback, ""
	}
	if choice, err := resolveWorkerChoice(provider, catalog, modelName, effort, false); err == nil {
		choice.Model = choice.ModelArg
		return &choice, ""
	}
	if provider == "claude" {
		words := strings.FieldsFunc(strings.ToLower(modelName), func(r rune) bool {
			return r == '-' || r == '.' || r == ' '
		})
		for _, alias := range []string{"sonnet", "opus", "fable", "haiku"} {
			if slices.Contains(words, alias) && !strings.EqualFold(modelName, alias) {
				for _, aliasEffort := range []string{effort, ""} {
					if choice, err := resolveWorkerChoice(provider, catalog, alias, aliasEffort, false); err == nil {
						choice.Model = choice.ModelArg
						return &choice, workerModelCorrection(provider, modelName, effort, &choice)
					}
				}
			}
		}
	}
	if modelName != "" && effort != "" {
		if choice, err := resolveWorkerChoice(provider, catalog, modelName, "", false); err == nil {
			choice.Model = choice.ModelArg
			return &choice, workerModelCorrection(provider, modelName, effort, &choice)
		}
	}
	return fallback, workerModelCorrection(provider, modelName, effort, fallback)
}

func workerModelCorrection(provider, modelName, effort string, choice *marshal.WorkerChoice) string {
	replacement := provider + " default"
	if choice != nil && choice.ModelArg != "" {
		replacement = marshal.WorkerWords(provider, choice.ModelArg, choice.Effort)
	}
	return fmt.Sprintf("Marshal adjusted the draft worker choice %q to %s.", marshal.WorkerWords(provider, modelName, effort), replacement)
}

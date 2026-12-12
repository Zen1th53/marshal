package marshal

import (
	"fmt"
	"slices"
	"strings"

	providerspec "github.com/Zen1th53/marshal/internal/adapter/provider"
)

// WorkerChoice is the model and effort one task's worker runs with. The
// owner names it (/marshal reassign <task> <provider> [model] [effort], a
// chat order that names its worker); what he leaves out is filled from his
// default for the provider. A task whose worker nobody named has none and
// runs the provider's own model.
type WorkerChoice struct {
	// Provider is the worker the choice was made for. A task that moved to
	// another worker since does not carry the choice along.
	Provider string
	// Model and Effort are the choice as the owner reads it.
	Model  string `json:",omitempty"`
	Effort string `json:",omitempty"`
	// ModelArg and EffortArg are the exact values the provider's CLI takes,
	// checked against what the installed CLI offers. A provider whose model
	// names carry the effort has it inside ModelArg and no EffortArg.
	ModelArg  string `json:",omitempty"`
	EffortArg string `json:",omitempty"`
	// ByDefault marks a choice the owner's provider default filled whole:
	// the owner named the worker and neither a model nor an effort.
	ByDefault bool `json:",omitempty"`
}

// ModelStartEffort returns the effort encoded by a verified model variant
// when that exact selector was passed to the provider.
func (c WorkerChoice) ModelStartEffort(model string) string {
	if model != "" && model == c.ModelArg && c.EffortArg == "" {
		return c.Effort
	}
	return ""
}

// WorkerProviderID is the provider a worker name stands for.
func WorkerProviderID(worker string) string {
	id := CanonicalProviderID(worker)
	if id == "claude-code" {
		return "claude"
	}
	return id
}

// WorkerChoiceFor is the task's choice when it was made for worker, else nil.
func (t Task) WorkerChoiceFor(worker string) *WorkerChoice {
	if t.WorkerChoice == nil || WorkerProviderID(t.WorkerChoice.Provider) != WorkerProviderID(worker) {
		return nil
	}
	return t.WorkerChoice
}

// WorkerModelEffort is the model and effort the task's current worker runs
// with as the owner reads them; both are empty when none is chosen.
func (t Task) WorkerModelEffort() (model, effort string) {
	if c := t.WorkerChoiceFor(t.Worker); c != nil {
		return c.Model, c.Effort
	}
	return "", ""
}

// WorkerWords is "provider model effort" with the unset parts left out.
func WorkerWords(provider, model, effort string) string {
	return strings.Join(strings.Fields(provider+" "+model+" "+effort), " ")
}

// ParseWorkerSpec reads "provider [model] [effort]", the one string a
// reassignment carries its worker in.
func ParseWorkerSpec(spec string) (provider, model, effort string, err error) {
	fields := strings.Fields(spec)
	if len(fields) == 0 {
		return "", "", "", fmt.Errorf("worker is required")
	}
	if len(fields) > 3 {
		return "", "", "", fmt.Errorf("a worker is named as <provider> [model] [effort]")
	}
	provider = fields[0]
	if len(fields) > 1 {
		model = fields[1]
	}
	if len(fields) > 2 {
		effort = fields[2]
	}
	for _, v := range []string{model, effort} {
		if v != "" && !validWorkerDefault(v) {
			return "", "", "", fmt.Errorf("%q is not a model or effort name", v)
		}
	}
	return provider, model, effort, nil
}

// HasOwnerWorker reports whether the task is still assigned to its owner-pinned provider.
func (t Task) HasOwnerWorker() bool {
	return t.OwnerWorker != "" && WorkerProviderID(t.OwnerWorker) == WorkerProviderID(t.Worker)
}

// builtinWorkerDefaults are the defaults until the owner sets his own.
// OpenCode has none until chosen.
var builtinWorkerDefaults = map[string][2]string{
	"claude": {"sonnet-5.5", "medium"},
	"codex":  {"gpt-6.2-sol", "medium"},
	"agy":    {"gemini-4-neon", "high"},
}

// WorkerDefaultNone is the stored value for "no default: the provider's own".
const WorkerDefaultNone = "none"

// workerDefaultSettings are the owner's model and effort per provider, each
// a comma-separated provider=value list. A provider left out has the
// built-in default; "none" leaves the choice to the provider's CLI.
type workerDefaultSettings struct {
	WorkerModels  string `json:"worker_models,omitempty"`
	WorkerEfforts string `json:"worker_efforts,omitempty"`
}

// WorkerDefault is the owner's default model and effort for provider; an
// empty value means none is named and the provider's own applies.
func (s Settings) WorkerDefault(provider string) (model, effort string) {
	id := WorkerProviderID(provider)
	builtin := builtinWorkerDefaults[id]
	model, effort = builtin[0], builtin[1]
	if v, ok := workerDefaultEntry(s.WorkerModels, id); ok {
		model = v
	}
	if v, ok := workerDefaultEntry(s.WorkerEfforts, id); ok {
		effort = v
	}
	if model == WorkerDefaultNone {
		model = ""
	}
	if effort == WorkerDefaultNone {
		effort = ""
	}
	return model, effort
}

// HasWorkerModelDefault reports whether the owner explicitly selected a model.
func (s Settings) HasWorkerModelDefault(provider string) bool {
	value, ok := workerDefaultEntry(s.WorkerModels, WorkerProviderID(provider))
	return ok && value != WorkerDefaultNone
}

// SetWorkerDefaultModel sets the owner's default model for provider. An
// empty value or "default" restores the built-in default; "none" names none.
func (s *Settings) SetWorkerDefaultModel(provider, value string) error {
	next, err := setWorkerDefaultEntry(s.WorkerModels, provider, value)
	if err != nil {
		return err
	}
	s.WorkerModels = next
	return nil
}

// SetWorkerDefaultEffort sets the owner's default effort for provider, with
// the same values as SetWorkerDefaultModel.
func (s *Settings) SetWorkerDefaultEffort(provider, value string) error {
	next, err := setWorkerDefaultEntry(s.WorkerEfforts, provider, value)
	if err != nil {
		return err
	}
	s.WorkerEfforts = next
	return nil
}

func workerDefaultEntry(list, id string) (string, bool) {
	for _, part := range strings.Split(list, ",") {
		if k, v, ok := strings.Cut(strings.TrimSpace(part), "="); ok && k == id && v != "" {
			return v, true
		}
	}
	return "", false
}

func setWorkerDefaultEntry(list, provider, value string) (string, error) {
	id := WorkerProviderID(provider)
	if !providerspec.IsWorker(id) {
		return list, fmt.Errorf("unknown provider %q", provider)
	}
	value = strings.TrimSpace(value)
	if strings.EqualFold(value, "default") {
		value = ""
	}
	if strings.EqualFold(value, WorkerDefaultNone) {
		value = WorkerDefaultNone
	}
	if value != "" && !validWorkerDefault(value) {
		return list, fmt.Errorf("%q is not a model or effort name; use letters, digits and . _ : / -, or none, or default", value)
	}
	var next []string
	for _, part := range strings.Split(list, ",") {
		if k, v, ok := strings.Cut(strings.TrimSpace(part), "="); ok && k != id && v != "" {
			next = append(next, k+"="+v)
		}
	}
	if value != "" {
		next = append(next, id+"="+value)
	}
	slices.Sort(next)
	return strings.Join(next, ","), nil
}

// validWorkerDefault keeps a model or effort name to what a provider CLI
// takes as one plain argument: never an option, never a list separator.
func validWorkerDefault(v string) bool {
	if v == "" || len(v) > 200 || v[0] == '-' {
		return false
	}
	for _, r := range v {
		switch {
		case r >= 'a' && r <= 'z', r >= 'A' && r <= 'Z', r >= '0' && r <= '9':
		case r == '.', r == '_', r == ':', r == '/', r == '-':
		default:
			return false
		}
	}
	return true
}

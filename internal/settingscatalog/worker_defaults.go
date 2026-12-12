package settingscatalog

import (
	"fmt"
	"strings"

	providerspec "github.com/Zen1th53/marshal/internal/adapter/provider"
	"github.com/Zen1th53/marshal/internal/marshal"
)

// workerDefaultRows are the owner's default model and effort for each
// provider's workers: <provider>-worker-model and <provider>-worker-effort.
// Native launches use these defaults when the task has no choice of its own.
func workerDefaultRows() []Descriptor {
	var rows []Descriptor
	for _, provider := range providerspec.WorkerIDs() {
		rows = append(rows,
			workerDefaultField(provider, "model", func(s marshal.Settings) string { m, _ := s.WorkerDefault(provider); return m }, (*marshal.Settings).SetWorkerDefaultModel),
			workerDefaultField(provider, "effort", func(s marshal.Settings) string { _, e := s.WorkerDefault(provider); return e }, (*marshal.Settings).SetWorkerDefaultEffort),
		)
	}
	return rows
}

// WorkerChoiceKey is the Web Board's one row for a provider's worker model and
// effort, "<provider>-worker-choice". It is not a catalogue row: its value is
// "<model> <effort>" and one change saves both or neither, as /model does.
func WorkerChoiceKey(provider string) string { return provider + "-worker-choice" }

// WorkerChoiceProvider returns the provider of a worker-choice key, or "".
func WorkerChoiceProvider(key string) string {
	for _, provider := range providerspec.WorkerIDs() {
		if key == WorkerChoiceKey(provider) {
			return provider
		}
	}
	return ""
}

// IsWorkerDefaultKey reports whether key is one half of a worker's model and
// effort. The Web Board changes the two only together (WorkerChoiceKey).
func IsWorkerDefaultKey(key string) bool {
	for _, provider := range providerspec.WorkerIDs() {
		if key == provider+"-worker-model" || key == provider+"-worker-effort" {
			return true
		}
	}
	return false
}

// ParseWorkerChoice splits a "<model> <effort>" value. Each half is a name,
// none (the provider's own) or default (the built-in choice); the halves are
// returned as written, in lower case for none and default. Neither may be
// empty or contain a space.
func ParseWorkerChoice(value string) (model, effort string, err error) {
	parts := strings.Fields(value)
	if len(parts) != 2 {
		return "", "", fmt.Errorf("a worker choice is one model and one effort, such as \"<model> <effort>\"")
	}
	model, effort = parts[0], strings.ToLower(parts[1])
	switch strings.ToLower(model) {
	case "default", marshal.WorkerDefaultNone:
		model = strings.ToLower(model)
	default:
		if !validSettingModel(model) {
			return "", "", fmt.Errorf("the model needs a model name (%s), none, or default", modelNameRule)
		}
	}
	switch effort {
	case "default", marshal.WorkerDefaultNone:
	default:
		if !validSettingEffort(effort) {
			return "", "", fmt.Errorf("the effort needs one of %s, none, or default", settingEffortNames)
		}
	}
	return model, effort, nil
}

func workerDefaultField(provider, what string, get func(marshal.Settings) string, set func(*marshal.Settings, string, string) error) Descriptor {
	key := provider + "-worker-" + what
	d := Descriptor{
		Key:      key,
		Label:    key,
		Kind:     "string",
		Editions: []string{"default", "governed"},
		Scope:    "project",
		Applies:  "next worker choice",
		Help:     "Default " + what + " for a native " + provider + " worker. A choice for the task takes precedence. The installed CLI must offer the default. Use none to clear the default, or default to restore the built-in value.",
	}
	d.get = func(s marshal.Settings) string {
		if v := get(s); v != "" {
			return v
		}
		return marshal.WorkerDefaultNone
	}
	d.Default = d.get(marshal.DefaultSettings())
	d.set = func(s *marshal.Settings, raw string) error {
		value := strings.TrimSpace(raw)
		if what == "model" {
			switch strings.ToLower(value) {
			case "", "default", marshal.WorkerDefaultNone:
			default:
				if !validSettingModel(value) {
					return fmt.Errorf("%s needs a model name (%s), none, or default", key, modelNameRule)
				}
			}
		}
		if what == "effort" {
			switch strings.ToLower(value) {
			case "", "default", marshal.WorkerDefaultNone:
			default:
				if !validSettingEffort(value) {
					return fmt.Errorf("%s needs one of %s, none, or default", key, settingEffortNames)
				}
			}
		}
		next := *s
		if err := set(&next, provider, value); err != nil {
			return err
		}
		if raw != d.get(*s) {
			*s = next
		}
		return nil
	}
	return d
}

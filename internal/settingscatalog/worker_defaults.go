package settingscatalog

import "github.com/Zen1th53/marshal/internal/marshal"

// workerDefaultRows are the owner's default model and effort for each
// provider's workers: <provider>-worker-model and <provider>-worker-effort.
// They fill what the owner leaves out when he names a worker for a task.
func workerDefaultRows() []Descriptor {
	var rows []Descriptor
	for _, provider := range marshal.WorkerDefaultProviders {
		rows = append(rows,
			workerDefaultField(provider, "model", func(s marshal.Settings) string { m, _ := s.WorkerDefault(provider); return m }, (*marshal.Settings).SetWorkerDefaultModel),
			workerDefaultField(provider, "effort", func(s marshal.Settings) string { _, e := s.WorkerDefault(provider); return e }, (*marshal.Settings).SetWorkerDefaultEffort),
		)
	}
	return rows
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
		Help:     "Default " + what + " when you name a " + provider + " worker for a task without one (/marshal reassign <task> " + provider + ", or an order that names " + provider + "). It is checked against what the installed " + provider + " offers; one it does not offer is not passed and the provider's own applies. Use none to name no default, or default for the built-in one.",
	}
	d.get = func(s marshal.Settings) string {
		if v := get(s); v != "" {
			return v
		}
		return marshal.WorkerDefaultNone
	}
	d.set = func(s *marshal.Settings, raw string) error { return set(s, provider, raw) }
	d.Default = d.get(marshal.DefaultSettings())
	return d
}

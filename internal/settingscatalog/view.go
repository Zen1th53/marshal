package settingscatalog

import "time"

const WorkerTestCommandKey = "worker-test-command"

// Change is a durable settings receipt.
type Change struct {
	Scope    string    `json:"scope,omitempty"`
	Applies  string    `json:"applies,omitempty"`
	ID       string    `json:"id"`
	Revision int64     `json:"revision"`
	Key      string    `json:"key"`
	Old      string    `json:"old"`
	New      string    `json:"new"`
	Actor    string    `json:"actor"`
	At       time.Time `json:"at"`
	// OldSaved says how a worker model or effort was saved before, because Old
	// reads the same for both: OldSavedDefault when it had no entry of its own.
	OldSaved string `json:"old_saved,omitempty"`
}

// The values of Change.OldSaved. Earlier versions did not record it.
const (
	OldSavedDefault = "default"
	OldSavedOwn     = "own"
)

// ForAudit keeps the presence of a test command without exposing its path or arguments.
func (c Change) ForAudit() Change {
	if c.Key == WorkerTestCommandKey {
		c.Old = workerTestCommandState(c.Old)
		c.New = workerTestCommandState(c.New)
	}
	return c
}

func workerTestCommandState(value string) string {
	if value == "" || value == "[empty]" {
		return "[empty]"
	}
	return "[configured]"
}

type Snapshot struct {
	Revision int64    `json:"revision"`
	Preset   string   `json:"preset"`
	Rows     []Row    `json:"rows"`
	Changes  []Change `json:"changes"`
	// Engines are the models and thinking levels that each installed engine
	// offers. An engine that was not read yet is not in it, which is not the
	// same as an engine with no models.
	Engines map[string]EngineChoices `json:"engines,omitempty"`
	// Talked are those that an engine offered in its last conversation as the
	// Marshal. They can have other names than in Engines, which workers use.
	Talked map[string]EngineChoices `json:"talked,omitempty"`
}

// MarshalEngineKey is the row of the Web Board that chooses which engine is the
// Marshal. It is kept as the project's planner, not among the project settings.
const MarshalEngineKey = "marshal-engine"

// EngineChoices is what one engine offers for new work.
type EngineChoices struct {
	Model EngineOptions `json:"model"`
	// Level has no options when the engine names no thinking levels.
	Level EngineOptions `json:"level"`
}

type EngineOptions struct {
	Options []EngineOption `json:"options"`
}

type EngineOption struct {
	ID      string `json:"id"`
	Name    string `json:"name"`
	Meaning string `json:"meaning,omitempty"`
	// Levels are the thinking levels of this model, when it has its own.
	Levels []string `json:"levels,omitempty"`
}

// PolicyRows displays mandatory runtime policy without presenting an edit control.
func PolicyRows() []Row {
	out := []Row{}
	for _, p := range [][2]string{{"independent-verifier", "required"}, {"design-conformance", "approved plan"}, {"scheduler", "plan order and independent file scopes"}, {"preset", "custom"}} {
		out = append(out, Row{Key: p[0], Value: p[1], Effective: p[1], Next: p[1], Scope: "build", Applies: "this build", Source: "edition policy", LockedReason: "fixed runtime policy", Help: "About this build"})
	}
	return out
}

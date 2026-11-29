package viewdata

import (
	"time"

	"github.com/Zen1th53/marshal/internal/model"
	"github.com/Zen1th53/marshal/internal/verification"
)

type PlanState struct {
	PlanID  string
	Version int64
	Status  string
	Digest  string
}
type CodexHealthReport struct {
	Available  bool   `json:"available"`
	BinaryPath string `json:"binary_path"`
	Version    string `json:"version"`
	// AppServerStatus is a narrow observation of whether the Codex home is
	// free of a user config.toml, not a claim that a provider turn has
	// executed: CONFIG_FREE, BLOCKED, or UNKNOWN. The JSON name is historical.
	AppServerStatus string            `json:"app_server_status"`
	AppServerReason string            `json:"app_server_reason,omitempty"`
	DefaultModel    string            `json:"default_model"`
	Checks          map[string]string `json:"checks"`
	Verdict         string            `json:"verdict"`
	CheckedAt       time.Time         `json:"checked_at"`
}
type ClaudeHealthReport struct {
	Available  bool   `json:"available"`
	BinaryPath string `json:"binary_path"`
	Version    string `json:"version"`
	// StreamStatus is a narrow configuration-boundary observation, not a claim
	// that a provider turn has executed. Its values remain operator truthful:
	// CONFIG_FREE, BLOCKED, or UNKNOWN.
	StreamStatus string            `json:"stream_status"`
	StreamReason string            `json:"stream_reason,omitempty"`
	DefaultModel string            `json:"default_model"`
	Checks       map[string]string `json:"checks"`
	Verdict      string            `json:"verdict"`
	CheckedAt    time.Time         `json:"checked_at"`
}
type CodexSessionSummary struct {
	SessionID string    `json:"session_id"`
	TaskID    string    `json:"task_id"`
	RunID     string    `json:"run_id"`
	Model     string    `json:"model"`
	Status    string    `json:"status"`
	StartedAt time.Time `json:"started_at"`
	EndedAt   time.Time `json:"ended_at"`
}
type ClaudeSessionSummary struct {
	SessionID string    `json:"session_id"`
	TaskID    string    `json:"task_id"`
	RunID     string    `json:"run_id"`
	Model     string    `json:"model"`
	Status    string    `json:"status"`
	StartedAt time.Time `json:"started_at"`
	EndedAt   time.Time `json:"ended_at"`
}
type RuntimeStatus struct {
	ProjectID     string
	ProjectName   string
	SchemaVersion int
	AgentCount    int
	SessionCount  int
	TaskCount     int
	LeaseCount    int
	Honeypot      string
}
type GoalProgress struct {
	Goal     model.GoalContract
	Criteria []verification.CriterionProgress
}
type BackupProof struct {
	// Digest is the backed-up database's SHA-256. It is the evidence the
	// backup happened: a path alone proves only that a name was chosen.
	Digest string
	// SchemaVersion records what the backup can be restored into.
	SchemaVersion int
	// CreatedAt is when it was written.
	CreatedAt time.Time
}

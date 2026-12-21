package app

import (
	"github.com/Zen1th53/marshal/internal/project"
	"path/filepath"

	"github.com/Zen1th53/marshal/internal/cloud"
	"github.com/Zen1th53/marshal/internal/projectid"
)

// Telemetry lines, as /status and the help show them.
const (
	TelemetryOnLine  = "anonymous telemetry: on (marshal telemetry disable turns it off)"
	TelemetryOffLine = "anonymous telemetry: off"
)

// TelemetryLine says, plainly, whether anonymous telemetry is on for this
// installation. It reads the saved choice and never creates an identity.
func TelemetryLine(root string) string {
	if !cloud.LoadConfig().Enabled() {
		return TelemetryOffLine
	}
	dir, err := cloud.MachineStateDir(filepath.Join(root, projectid.StateDirName))
	if err != nil {
		return TelemetryOffLine
	}
	if st, err := cloud.NewStore(dir).Load(); err == nil && st.TelemetryEnabled() {
		return TelemetryOnLine
	}
	return TelemetryOffLine
}

// MarshalProviderName is the display name of the project's saved Marshal
// provider, or "" when none is saved yet.
func MarshalProviderName(root string) string {
	name := project.SavedPlanner(root)
	if name == "" {
		return ""
	}
	return ProviderDisplayName(name)
}

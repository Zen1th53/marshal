package vm

import (
	"slices"

	"github.com/Zen1th53/marshal/internal/settingscatalog"
)

// StatusPreset includes the complete editor order. Selecting one replaces
// only ConsolePreference.Layout, leaving Advanced unchanged.
type StatusPreset struct {
	ID, Name  string
	Suggested bool
	Layout    []settingscatalog.StatusSegment
}

// StatusPresets returns independent layouts in shortcut order.
func StatusPresets() []StatusPreset {
	return []StatusPreset{
		{"default", "Default", true, settingscatalog.DefaultConsolePreference().Layout},
		{"lean", "Lean", false, settingscatalog.StatusLayout("engine", "branch", "ctx")},
		{"repo", "Repository", false, settingscatalog.StatusLayout("path", "branch", "engine", "ctx", "tokens")},
		{"full", "Everything", false, settingscatalog.StatusLayout(settingscatalog.StatusIDs()...)},
	}
}

// StatusPreview describes the configured line before availability and width
// filtering. Render the compact mode switch first when CompactMode is true.
// Never persist a filtered preview back into the editor layout.
type StatusPreview struct {
	Enabled     []string
	CompactMode bool
	PresetID    string // empty for a custom line
}

func PreviewStatus(layout []settingscatalog.StatusSegment) StatusPreview {
	enabled := enabledStatusIDs(layout)
	preview := StatusPreview{Enabled: enabled, CompactMode: !slices.Contains(enabled, "mode")}
	for _, preset := range StatusPresets() {
		if slices.Equal(enabled, enabledStatusIDs(preset.Layout)) {
			preview.PresetID = preset.ID
			break
		}
	}
	return preview
}

func enabledStatusIDs(layout []settingscatalog.StatusSegment) []string {
	ids := make([]string, 0, len(layout))
	for _, segment := range layout {
		if segment.Enabled {
			ids = append(ids, segment.ID)
		}
	}
	return ids
}

// StatusLabels supplies editor labels keyed by the stable preference IDs.
func StatusLabels() map[string]string {
	return map[string]string{
		"mode":   "Mode",
		"engine": "Engine and model",
		"path":   "Folder",
		"branch": "Branch and dirty count",
		"plan":   "Account plan",
		"task":   "Task progress",
		"ctx":    "Context gauge",
		"tokens": "Tokens in context",
		"limits": "Limits",
		"rate":   "Model speed (t/s)",
		"resets": "Who resets next",
		"turn":   "Turn time",
		"host":   "CPU and temperature",
		"time":   "Time",
	}
}

// StatusDropOrder lists whole segments to omit when the Web line overflows.
// Mode remains accessible even when the editor switch is off.
func StatusDropOrder() []string {
	return append(statusDropPrefix(), "host")
}

// TerminalStatusDropOrder preserves host warnings. A regular mode segment
// drops last. The compact switch stays pinned when mode is disabled.
func TerminalStatusDropOrder(compactMode bool) []string {
	order := statusDropPrefix()
	if compactMode {
		return order
	}
	return append(order, "mode")
}

func statusDropPrefix() []string {
	return []string{"rate", "time", "turn", "tokens", "plan", "path", "branch", "ctx", "task", "resets", "limits", "engine"}
}

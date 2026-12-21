package settingscatalog

import (
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
)

const ConsolePreferenceKey = "console-display"

// ConsolePreference is shared across clients. Layout includes disabled segments
// in editor order. A preset is a starting point, never a reference to resolve
// again on launch or resize.
type ConsolePreference struct {
	Version  int             `json:"version"`
	Advanced bool            `json:"advanced"`
	Layout   []StatusSegment `json:"layout"`
}

type StatusSegment struct {
	ID      string `json:"id"`
	Enabled bool   `json:"enabled"`
}

// StatusIDs returns the canonical editor order before applying a preset.
func StatusIDs() []string {
	return []string{"mode", "engine", "path", "branch", "plan", "task", "ctx", "tokens", "limits", "host", "time"}
}

// StatusLayout puts enabled segments first, followed by the remaining
// segments in canonical order. Use only for presets, never for saved layouts.
func StatusLayout(enabled ...string) []StatusSegment {
	layout := make([]StatusSegment, 0, len(StatusIDs()))
	for _, id := range enabled {
		layout = append(layout, StatusSegment{id, true})
	}
	for _, id := range StatusIDs() {
		if !slices.Contains(enabled, id) {
			layout = append(layout, StatusSegment{id, false})
		}
	}
	return layout
}

func DefaultConsolePreference() ConsolePreference {
	return ConsolePreference{Version: 1, Layout: StatusLayout("mode", "engine", "path", "branch", "plan", "task", "limits", "host")}
}

// ConsolePreferenceFor returns a fresh, editable copy. On damaged or newer
// records it returns safe display defaults and an error. Do not save that
// fallback over the original. Visitors keep edits in their local copy only.
func ConsolePreferenceFor(p Preferences) (ConsolePreference, error) {
	raw, ok := p.Values[ConsolePreferenceKey]
	if !ok {
		return DefaultConsolePreference(), nil
	}
	c, err := decodeConsolePreference(raw)
	if err != nil {
		return DefaultConsolePreference(), err
	}
	return c, nil
}

func decodeConsolePreference(raw string) (ConsolePreference, error) {
	// A missing or null switch must not silently disable a segment or Advanced.
	var record struct {
		Version  int   `json:"version"`
		Advanced *bool `json:"advanced"`
		Layout   []struct {
			ID      string `json:"id"`
			Enabled *bool  `json:"enabled"`
		} `json:"layout"`
	}
	dec := json.NewDecoder(strings.NewReader(raw))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&record); err != nil || strings.TrimSpace(raw[dec.InputOffset():]) != "" {
		return ConsolePreference{}, errors.New("invalid console preference")
	}
	if record.Version != 1 {
		return ConsolePreference{}, fmt.Errorf("unsupported console preference version %d", record.Version)
	}
	ids := StatusIDs()
	if record.Advanced == nil || len(record.Layout) != len(ids) {
		return ConsolePreference{}, errors.New("incomplete console preference")
	}
	c := ConsolePreference{Version: record.Version, Advanced: *record.Advanced}
	seen := make(map[string]bool)
	for _, segment := range record.Layout {
		if segment.Enabled == nil || !slices.Contains(ids, segment.ID) || seen[segment.ID] {
			return ConsolePreference{}, errors.New("invalid status segment")
		}
		seen[segment.ID] = true
		c.Layout = append(c.Layout, StatusSegment{segment.ID, *segment.Enabled})
	}
	return c, nil
}

// ApplyConsolePreference saves an explicit owner edit at the revision from
// ReadPreferences. Pass the authenticated actor and reload on a stale revision.
func ApplyConsolePreference(path string, c ConsolePreference, actor string, expected int64) (Preferences, error) {
	data, err := json.Marshal(c)
	if err != nil {
		return Preferences{}, err
	}
	return ApplyPreference(path, ConsolePreferenceKey, string(data), actor, expected)
}

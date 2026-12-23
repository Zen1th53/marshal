package settingscatalog

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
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
	HideDots bool            `json:"hideDots,omitempty"`
	Layout   []StatusSegment `json:"layout"`
}

type StatusSegment struct {
	ID      string `json:"id"`
	Enabled bool   `json:"enabled"`
}

// StatusIDs returns the canonical editor order before applying a preset.
func StatusIDs() []string {
	return []string{"mode", "engine", "path", "branch", "plan", "task", "ctx", "tokens", "limits", "rate", "resets", "turn", "host", "time"}
}

// addedStatusIDs are the segments that older version 1 records do not hold.
// Reading such a record appends them switched off.
var addedStatusIDs = []string{"rate", "resets", "turn"}

// firstDefaultLayout is the default from before addedStatusIDs. It is a
// record of saved data, so never derive it from the current segments.
var firstDefaultLayout = []StatusSegment{
	{"mode", true}, {"engine", true}, {"path", true}, {"branch", true}, {"plan", true}, {"task", true},
	{"limits", true}, {"host", true}, {"ctx", false}, {"tokens", false}, {"time", false},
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

// DefaultConsolePreference leaves "resets" off: with one account per provider
// the limits segment already shows the same reset time.
func DefaultConsolePreference() ConsolePreference {
	return ConsolePreference{Version: 1, Layout: StatusLayout("mode", "engine", "path", "branch", "plan", "task", "limits", "rate", "host")}
}

// ConsolePreferenceFor returns a fresh, editable copy. On damaged or newer
// records it returns safe display defaults and an error. Do not save that
// fallback over the original. Visitors keep edits in their local copy only.
// Reading never rewrites an older record. The next edit saves all segments.
func ConsolePreferenceFor(p Preferences) (ConsolePreference, error) {
	raw, ok := p.Values[ConsolePreferenceKey]
	if !ok {
		return DefaultConsolePreference(), nil
	}
	c, older, err := decodeConsoleRecord(raw)
	if err != nil {
		return DefaultConsolePreference(), err
	}
	if older {
		c = followDefault(c)
	}
	return c, nil
}

// followDefault gives an older record the current default only when its layout
// is exactly the earlier default. Every other saved layout keeps its choices.
func followDefault(c ConsolePreference) ConsolePreference {
	if slices.Equal(c.Layout[:len(firstDefaultLayout)], firstDefaultLayout) {
		c.Layout = DefaultConsolePreference().Layout
	}
	return c
}

// decodeConsoleObject consumes each required field exactly once. The standard
// struct decoder accepts duplicate and case-folded names with last-value wins.
func decodeConsoleObject(raw string, fields map[string]any, optional ...string) error {
	invalid := errors.New("invalid console preference object")
	dec := json.NewDecoder(strings.NewReader(raw))
	if tok, err := dec.Token(); err != nil || tok != json.Delim('{') {
		return invalid
	}
	for dec.More() {
		tok, err := dec.Token()
		name, ok := tok.(string)
		if err != nil || !ok || fields[name] == nil {
			return invalid
		}
		if err := dec.Decode(fields[name]); err != nil {
			return invalid
		}
		delete(fields, name)
	}
	for _, name := range optional {
		delete(fields, name)
	}
	if tok, err := dec.Token(); err != nil || tok != json.Delim('}') || len(fields) != 0 {
		return invalid
	}
	if strings.TrimLeft(raw[dec.InputOffset():], " \t\r\n") != "" {
		return invalid
	}
	return nil
}

func decodeConsolePreference(raw string) (ConsolePreference, error) {
	c, _, err := decodeConsoleRecord(raw)
	return c, err
}

// decodeConsoleRecord always returns every segment. The addedStatusIDs that
// the record does not hold are then last and switched off. older reports a
// record that has none of them.
func decodeConsoleRecord(raw string) (c ConsolePreference, older bool, err error) {
	var version int
	var advanced *bool
	var hideDots json.RawMessage
	var layout []json.RawMessage
	if err := decodeConsoleObject(raw, map[string]any{
		"version": &version, "advanced": &advanced, "layout": &layout, "hideDots": &hideDots,
	}, "hideDots"); err != nil {
		return ConsolePreference{}, false, err
	}
	if version != 1 {
		return ConsolePreference{}, false, fmt.Errorf("unsupported console preference version %d", version)
	}
	ids := StatusIDs()
	if advanced == nil {
		return ConsolePreference{}, false, errors.New("incomplete console preference")
	}
	c = ConsolePreference{Version: version, Advanced: *advanced}
	switch string(hideDots) {
	case "", "false": // Older records show dots by default.
	case "true":
		c.HideDots = true
	default:
		return ConsolePreference{}, false, errors.New("invalid backdrop preference")
	}
	seen := make(map[string]bool)
	for _, rawSegment := range layout {
		var id string
		var enabled *bool
		if err := decodeConsoleObject(string(rawSegment), map[string]any{"id": &id, "enabled": &enabled}); err != nil {
			return ConsolePreference{}, false, err
		}
		if enabled == nil || !slices.Contains(ids, id) || seen[id] {
			return ConsolePreference{}, false, errors.New("invalid status segment")
		}
		seen[id] = true
		c.Layout = append(c.Layout, StatusSegment{id, *enabled})
	}
	older = true
	for _, id := range ids {
		added := slices.Contains(addedStatusIDs, id)
		if seen[id] {
			older = older && !added
			continue
		}
		if !added {
			return ConsolePreference{}, false, errors.New("incomplete console preference")
		}
		c.Layout = append(c.Layout, StatusSegment{id, false})
	}
	return c, older, nil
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

// ConsolePreferenceReset is the value with which the owner goes back to the
// default layout. It is the only save that replaces a record this version
// cannot read; the record is first kept as DamagedConsolePath.
const ConsolePreferenceReset = "reset"

// DamagedConsolePath names the copy of the unreadable record that the reset
// of the given revision replaced.
func DamagedConsolePath(path string, revision int64) string {
	return fmt.Sprintf("%s.console-display-%d", path, revision)
}

func keepDamagedConsole(path string, p Preferences) error {
	name := DamagedConsolePath(path, p.Revision)
	if err := os.WriteFile(name, []byte(p.Values[ConsolePreferenceKey]), 0o600); err != nil {
		return fmt.Errorf("the saved layout could not be copied, so nothing was reset: %w", err)
	}
	return nil
}

// DisplayChanges projects user receipts for settings snapshots. Keep the
// complete old and new values in Preferences for persistence and audit.
func (p Preferences) DisplayChanges() []Change {
	// Adjacent edits usually share an endpoint. Decode each distinct layout
	// only once per snapshot, including when Advanced is toggled repeatedly.
	type record struct {
		ConsolePreference
		older bool
	}
	cache := make(map[string]record)
	lookup := func(raw string) record {
		if r, ok := cache[raw]; ok {
			return r
		}
		c, older, err := decodeConsoleRecord(raw)
		if err != nil {
			c = ConsolePreference{}
		}
		cache[raw] = record{c, older}
		return cache[raw]
	}
	out := make([]Change, 0, len(p.Changes))
	for _, c := range p.Changes {
		if c.Key == ConsolePreferenceKey {
			old, next := lookup(c.Old), lookup(c.New)
			// The first edit of an older record started from what the editor
			// showed. Receipts between two older records stay as they were.
			if old.older && !next.older {
				old.ConsolePreference = followDefault(old.ConsolePreference)
			}
			c.Old, c.New = consoleChangeSummary(old.ConsolePreference, next.ConsolePreference)
		}
		out = append(out, Change{ID: c.ID, Revision: c.Revision, Key: c.Key, Old: c.Old, New: c.New, Actor: c.Actor, At: c.At})
	}
	return out
}

func consoleChangeSummary(old, next ConsolePreference) (string, string) {
	if old.Version == 0 || next.Version == 0 {
		return "details unavailable", "details unavailable"
	}
	first, count := -1, 0
	for i, segment := range old.Layout {
		if segment != next.Layout[i] {
			if first < 0 {
				first = i
			}
			count++
		}
	}
	summary := func(c ConsolePreference) string {
		state := func(on bool) string {
			if on {
				return "on"
			}
			return "off"
		}
		var parts []string
		if old.HideDots != next.HideDots {
			parts = append(parts, "Dotted backdrop "+state(!c.HideDots))
		}
		if old.Advanced != next.Advanced || (count == 0 && len(parts) == 0) {
			parts = append(parts, "Advanced "+state(c.Advanced))
		}
		if count > 0 {
			s := c.Layout[first]
			slot := fmt.Sprintf("Position %d: %s %s", first+1, s.ID, state(s.Enabled))
			if count > 1 {
				slot += fmt.Sprintf(" (+%d more)", count-1)
			}
			parts = append(parts, slot)
		}
		return strings.Join(parts, ", ")
	}
	return summary(old), summary(next)
}

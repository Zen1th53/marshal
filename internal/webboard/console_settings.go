package webboard

import (
	"context"
	"encoding/json"
	"errors"
	"strings"

	"github.com/Zen1th53/marshal/internal/board/vm"
	"github.com/Zen1th53/marshal/internal/settingscatalog"
	"github.com/Zen1th53/marshal/internal/store"
)

// ConsoleSettings projects only the display preference and editor metadata.
// Revision belongs to the user record. The settings/set capability retains
// the project revision required by the durable settings queue.
type ConsoleSettings struct {
	Revision   int64                             `json:"revision"`
	Preference settingscatalog.ConsolePreference `json:"preference"`
	Labels     map[string]string                 `json:"labels"`
	Presets    []consolePreset                   `json:"presets"`
	DropOrder  []string                          `json:"dropOrder"`
}

type consolePreset struct {
	ID        string                          `json:"id"`
	Name      string                          `json:"name"`
	Suggested bool                            `json:"suggested"`
	Layout    []settingscatalog.StatusSegment `json:"layout"`
}

// EnableConsole opts the owner settings source into Console reads and edits.
// Only the host supplies the path, which never travels in a frame or intent.
func (s *SettingsState) EnableConsole(path string, projectRevision int64) {
	s.consolePath, s.projectRevision = path, projectRevision
}

func readConsoleSettings(path string) *ConsoleSettings {
	p, err := settingscatalog.ReadPreferences(path)
	if err != nil || p.Revision < 0 {
		return nil
	}
	pref, err := settingscatalog.ConsolePreferenceFor(p)
	if err != nil {
		return nil
	}
	c := &ConsoleSettings{Revision: p.Revision, Preference: pref, Labels: vm.StatusLabels(), DropOrder: vm.StatusDropOrder()}
	for _, preset := range vm.StatusPresets() {
		c.Presets = append(c.Presets, consolePreset{preset.ID, preset.Name, preset.Suggested, preset.Layout})
	}
	return c
}

func (s *SettingsState) attachConsole(c *ConsoleSettings, writable bool) {
	s.Console = c
	if c == nil || !writable || s.Capabilities == nil {
		return
	}
	s.Capabilities = append(s.Capabilities, SettingCapability{Op: "settings/set", Target: Target{"setting", settingscatalog.ConsolePreferenceKey}, Revision: s.projectRevision})
}

// Check both the outer command and its separately encoded edit. Struct
// decoding accepts case aliases and silently merges repeated object members.
func uniqueConsoleFields(d *json.Decoder) bool {
	token, err := d.Token()
	if err != nil {
		return false
	}
	switch token {
	case json.Delim('{'):
		seen := make(map[string]bool)
		for d.More() {
			key, err := d.Token()
			name, ok := key.(string)
			if err != nil || !ok {
				return false
			}
			name = strings.ToUpper(strings.ToLower(name))
			if seen[name] || !uniqueConsoleFields(d) {
				return false
			}
			seen[name] = true
		}
	case json.Delim('['):
		for d.More() {
			if !uniqueConsoleFields(d) {
				return false
			}
		}
	default:
		return true
	}
	_, err = d.Token()
	return err == nil
}

// The string value binds the user revision and full layout to the same
// preview digest. Never accept the catalog's display fallback as an edit.
func parseConsoleEdit(value string) (settingscatalog.ConsolePreference, int64, error) {
	var edit struct {
		Revision   *int64          `json:"revision"`
		Preference json.RawMessage `json:"preference"`
	}
	d := json.NewDecoder(strings.NewReader(value))
	d.DisallowUnknownFields()
	if !uniqueConsoleFields(json.NewDecoder(strings.NewReader(value))) || d.Decode(&edit) != nil || strings.TrimSpace(value[d.InputOffset():]) != "" || edit.Revision == nil || *edit.Revision < 0 {
		return settingscatalog.ConsolePreference{}, 0, errors.New("invalid console edit")
	}
	pref, err := settingscatalog.ConsolePreferenceFor(settingscatalog.Preferences{Values: map[string]string{settingscatalog.ConsolePreferenceKey: string(edit.Preference)}})
	return pref, *edit.Revision, err
}

// ApplyConsoleEdit runs inside Action.Commit with the workspace target held.
// Claim the queued identity before touching preferences. An interrupted
// receipt cannot establish whether the separate file transaction committed.
func ApplyConsoleEdit(st *store.Store, path string, i store.WebIntent) Result {
	pref, revision, err := parseConsoleEdit(i.Value)
	if err != nil || i.Op != "settings/set" || i.TargetKind != "setting" || i.Key != settingscatalog.ConsolePreferenceKey || i.Owner != "owner" || path == "" {
		return Result{Status: "refused", Text: "Invalid Console setting."}
	}
	ctx := context.Background()
	if err := st.StartWebRequest(ctx, i, i.Key); err != nil {
		return Result{Status: "refused", Text: "Could not record the Console change."}
	}
	next, err := settingscatalog.ApplyConsolePreference(path, pref, i.Owner, revision)
	receipt := store.WebReceipt{RequestID: i.RequestID, Status: "applied", Code: "applied", Revision: next.Revision, Effects: []string{i.Key}, Result: "Console preferences saved."}
	status := "done"
	if err != nil {
		receipt = store.WebReceipt{RequestID: i.RequestID, Status: "refused", Code: "stale_or_locked", Revision: revision, Effects: []string{}, Result: "Could not save Console preferences. Refresh before editing again."}
		status = "refused"
	}
	if err := st.FinishWebRequest(ctx, i, receipt); err != nil {
		return Result{Status: "started", Text: "Check the receipt and refresh Console preferences before editing again."}
	}
	return Result{Status: status, Text: receipt.Result}
}

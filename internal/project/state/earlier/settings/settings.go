package settings

import (
	"encoding/json"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
)

// User is what the user had chosen for every project. "" means that nothing
// was chosen; a default of the earlier Marshal is never given as a choice.
type User struct {
	CrashReports string // "ask", "always" or "never"
	OpenWeb      string // "on" or "off"
	Appearance   string // "light": the only choice of then that still has a like
	Updates      string // look for newer versions: "on" or "off"
	Movement     string // "on" or "off"
	CodexHome    string // the folder of the chosen Codex account, such as "~/.codex-2"
	// Other names in plain words what was chosen and has no like here, such as
	// "the look for high contrast".
	Other []string
}

// Start is what the Marshal's conversation of one project was started with.
type Start struct{ Engine, Model, Effort string }

// preferences is the file with the user's choices.
type preferences struct {
	Values  map[string]string `json:"values"`
	Changes []change          `json:"changes"`
}

// readPreferences reads it. Without a file nothing was chosen.
func readPreferences() (kept preferences, err error) {
	dir, err := os.UserConfigDir()
	if err != nil {
		return kept, nil // then there was no place for them either
	}
	data, err := os.ReadFile(filepath.Join(dir, "marshal", "preferences.json"))
	if errors.Is(err, fs.ErrNotExist) {
		return kept, nil
	}
	if err == nil {
		err = json.Unmarshal(data, &kept)
	}
	return kept, err
}

// ReadUser reads the user's choices, without the one of ReadHeat.
func ReadUser() (User, error) {
	kept, err := readPreferences()
	if err != nil {
		return User{}, err
	}
	one := func(key string, known ...string) string {
		if v := kept.Values[key]; slices.Contains(known, v) {
			return v
		}
		return ""
	}
	var other []string
	switch kept.Values["display-theme"] {
	case "high-contrast":
		other = append(other, "the look for high contrast")
	case "no-color", "monochrome":
		other = append(other, "the look without colours")
	}
	return User{
		CrashReports: one("crash-reports", "ask", "always", "never"),
		OpenWeb:      one("web-auto-open", "on", "off"),
		Appearance:   one("display-theme", "light"),
		Updates:      one("update-check", "on", "off"),
		Movement:     one("display-animation", "on", "off"),
		CodexHome:    codexHome(kept.Values, kept.Changes),
		Other:        other,
	}, nil
}

// ReadStart reads the saved settings of a project.
func ReadStart(data []byte) (Start, error) {
	var s struct {
		Model  string `json:"marshal_model"`
		Effort string `json:"marshal_effort"`
		Engine string `json:"marshal_model_provider"`
	}
	if err := json.Unmarshal(data, &s); err != nil || s.Engine == "" || s.Model == "" && s.Effort == "" {
		// A choice counted only for its engine, and the engine alone was no choice.
		return Start{}, err
	}
	return Start{Engine: s.Engine, Model: s.Model, Effort: s.Effort}, nil
}

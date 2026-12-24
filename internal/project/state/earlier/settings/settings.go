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
	Limits       string // "on" or "off": read the limits with the user's Claude sign-in
	Animation    string // "on" or "off"
}

// Start is what the Marshal's conversation of one project was started with.
type Start struct{ Engine, Model, Effort string }

// ReadUser reads the user's choices. Without a file there are none.
func ReadUser() (User, error) {
	dir, err := os.UserConfigDir()
	if err != nil {
		return User{}, nil // then there was no place for them either
	}
	data, err := os.ReadFile(filepath.Join(dir, "marshal", "preferences.json"))
	if errors.Is(err, fs.ErrNotExist) {
		return User{}, nil
	}
	var kept struct {
		Values map[string]string `json:"values"`
	}
	if err == nil {
		err = json.Unmarshal(data, &kept)
	}
	if err != nil {
		return User{}, err
	}
	one := func(key string, known ...string) string {
		if v := kept.Values[key]; slices.Contains(known, v) {
			return v
		}
		return ""
	}
	return User{
		CrashReports: one("crash-reports", "ask", "always", "never"),
		OpenWeb:      one("web-auto-open", "on", "off"),
		Appearance:   one("display-theme", "light"),
		Limits:       one("read-claude-limits", "on", "off"),
		Animation:    one("display-animation", "on", "off"),
	}, nil
}

// ReadStart reads the saved settings of a project.
func ReadStart(data []byte) (Start, error) {
	var s struct {
		Model  string `json:"marshal_model"`
		Effort string `json:"marshal_effort"`
		Engine string `json:"marshal_model_provider"`
	}
	if err := json.Unmarshal(data, &s); err != nil || s.Engine == "" { // a choice without its engine counted for none
		return Start{}, err
	}
	return Start{Engine: s.Engine, Model: s.Model, Effort: s.Effort}, nil
}

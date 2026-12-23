package store

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/Zen1th53/marshal/internal/settingscatalog"
)

// testdata/preferences-0.9.2.json was written by the settings code of the
// released 0.9.2. Its values stay the owner's choices.
func TestSettingsFileOfRelease092(t *testing.T) {
	written, err := os.ReadFile("testdata/preferences-0.9.2.json")
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(t.TempDir(), "preferences.json")
	if err := os.WriteFile(path, written, 0o600); err != nil {
		t.Fatal(err)
	}
	values := map[string]string{
		"update-check": "off", "display-theme": "light", "display-animation": "off", "web-auto-open": "on",
		"thermal-trigger": "80", "thermal-release": "70", "crash-reports": "always",
	}
	check := func() {
		t.Helper()
		p, err := settingscatalog.ReadPreferences(path)
		if err != nil {
			t.Fatal(err)
		}
		want := map[string]SettingIntegrity{settingscatalog.CodexHomeKey: SettingRecorded}
		for key, value := range values {
			want[key] = SettingRecorded
			if got := settingscatalog.Preference(p, key); got != value {
				t.Errorf("%s is %q, saved as %q", key, got, value)
			}
		}
		if got := settingscatalog.CodexHomePreference(p); got != "~/.codex-3" {
			t.Errorf("the Codex home is %q", got)
		}
		wantIntegrity(t, path, want)
	}
	check()
	wantIntegrity(t, path, map[string]SettingIntegrity{"read-claude-limits": SettingUnsaved})

	// The first change by this version leaves the others as they were.
	saveSetting(t, path, "update-check", "on")
	values["update-check"] = "on"
	check()
}

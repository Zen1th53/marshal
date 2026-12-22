package store

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	"github.com/Zen1th53/marshal/internal/settingscatalog"
)

func saveSetting(t *testing.T, path, key, value string) {
	t.Helper()
	p, err := settingscatalog.ReadPreferences(path)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := settingscatalog.ApplyPreference(path, key, value, "owner", p.Revision); err != nil {
		t.Fatalf("save %s=%s: %v", key, value, err)
	}
}

// editSettingsFile changes the values the way an editor would: the records stay.
func editSettingsFile(t *testing.T, path string, edit func(values map[string]any)) {
	t.Helper()
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var file map[string]any
	if err := json.Unmarshal(raw, &file); err != nil {
		t.Fatal(err)
	}
	edit(file["values"].(map[string]any))
	if raw, err = json.MarshalIndent(file, "", "  "); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, raw, 0o600); err != nil {
		t.Fatal(err)
	}
}

func wantIntegrity(t *testing.T, path string, want map[string]SettingIntegrity) {
	t.Helper()
	before, _ := os.ReadFile(path)
	for key, state := range want {
		p, err := settingscatalog.ReadScopedPreference(path, key)
		if err != nil {
			t.Fatal(err)
		}
		if got := CheckSavedSetting(p, key); got != state {
			t.Errorf("%s is %q, want %q", key, got, state)
		}
	}
	if after, _ := os.ReadFile(path); !bytes.Equal(before, after) {
		t.Error("checking changed the settings file")
	}
}

func TestSettingChangedOutsideIsNamed(t *testing.T) {
	path := filepath.Join(t.TempDir(), "preferences.json")
	wantIntegrity(t, path, map[string]SettingIntegrity{"update-check": SettingUnsaved, "codex-home": SettingUnsaved})

	saveSetting(t, path, "update-check", "off")
	saveSetting(t, path, "display-theme", "light")
	saveSetting(t, path, "thermal-release", "70")
	saveSetting(t, path, "thermal-trigger", "80")
	saveSetting(t, path, "thermal-release", "75")
	wantIntegrity(t, path, map[string]SettingIntegrity{
		"update-check": SettingRecorded, "display-theme": SettingRecorded,
		"thermal-trigger": SettingRecorded, "thermal-release": SettingRecorded,
		"crash-reports": SettingUnsaved,
	})

	editSettingsFile(t, path, func(values map[string]any) {
		values["update-check"] = "on"      // changed
		values["crash-reports"] = "always" // added
		delete(values, "display-theme")    // removed
		values["thermal-release"] = "70"   // back to an older value of the owner's
	})
	edited := map[string]SettingIntegrity{
		"update-check": SettingChangedOutside, "crash-reports": SettingChangedOutside,
		"display-theme": SettingChangedOutside, "thermal-release": SettingChangedOutside,
		"thermal-trigger": SettingRecorded, "web-auto-open": SettingUnsaved,
	}
	wantIntegrity(t, path, edited)

	// Saving another setting carries the edited values along. That must not
	// turn them into the owner's choice.
	saveSetting(t, path, "web-auto-open", "on")
	edited["web-auto-open"] = SettingRecorded
	wantIntegrity(t, path, edited)

	// The owner settles one by keeping its value and one by choosing another.
	saveSetting(t, path, "update-check", "on")
	saveSetting(t, path, "crash-reports", "never")
	edited["update-check"], edited["crash-reports"] = SettingRecorded, SettingRecorded
	wantIntegrity(t, path, edited)
}

func TestSettingsFileWrittenByHand(t *testing.T) {
	path := filepath.Join(t.TempDir(), "preferences.json")
	if err := os.WriteFile(path, []byte(`{"values":{"read-claude-limits":"on"}}`), 0o600); err != nil {
		t.Fatal(err)
	}
	wantIntegrity(t, path, map[string]SettingIntegrity{
		"read-claude-limits": SettingChangedOutside, "update-check": SettingUnsaved,
	})
}

// Files from before this check hold the same records, or in a project one plain
// word. Neither may be called an outside change.
func TestSettingIntegrityKeepsOlderFiles(t *testing.T) {
	dir := t.TempDir()
	user := filepath.Join(dir, "synthetic_preferences.json")
	saved := `{"revision":3,"values":{"crash-reports":"always","update-check":"off"},"changes":[` +
		`{"id":"a1","key":"update-check","old":"on","new":"off","actor":"owner","at":"2026-12-10T08:00:00Z","revision":1},` +
		`{"id":"a2","key":"crash-reports","old":"ask","new":"never","actor":"owner","at":"2026-12-10T08:01:00Z","revision":2},` +
		`{"id":"a3","key":"crash-reports","old":"never","new":"always","actor":"owner","at":"2026-12-10T08:02:00Z","revision":3}]}`
	if err := os.WriteFile(user, []byte(saved), 0o600); err != nil {
		t.Fatal(err)
	}
	wantIntegrity(t, user, map[string]SettingIntegrity{
		"update-check": SettingRecorded, "crash-reports": SettingRecorded, "read-claude-limits": SettingUnsaved,
	})

	for key, word := range map[string]string{"notifications": "off", "memory-channel": "prompt", "session-import": "off"} {
		path := filepath.Join(dir, "synthetic_"+key)
		wantIntegrity(t, path, map[string]SettingIntegrity{key: SettingUnsaved})
		if err := os.WriteFile(path, []byte(word+"\n"), 0o600); err != nil {
			t.Fatal(err)
		}
		wantIntegrity(t, path, map[string]SettingIntegrity{key: SettingUnverified})
		p, err := settingscatalog.ReadScopedPreference(path, key)
		if err != nil || settingscatalog.Preference(p, key) != word {
			t.Fatalf("%s is no longer %q: %v", key, word, err)
		}
		if _, err := settingscatalog.WriteScopedPreference(path, key, word, "owner"); err != nil {
			t.Fatal(err)
		}
		wantIntegrity(t, path, map[string]SettingIntegrity{key: SettingRecorded})
		editSettingsFile(t, path, func(values map[string]any) { values[key] = "on" })
		wantIntegrity(t, path, map[string]SettingIntegrity{key: SettingChangedOutside})
	}
}

// A file keeps a limited number of records. A value whose record Marshal itself
// dropped cannot be verified, and is not an outside change.
func TestSettingIntegrityAfterRecordsWereCut(t *testing.T) {
	path := filepath.Join(t.TempDir(), "preferences.json")
	saveSetting(t, path, "update-check", "off")
	for i := 1; i < preferenceHistory; i++ {
		saveSetting(t, path, "display-animation", []string{"on", "off"}[i%2])
	}
	wantIntegrity(t, path, map[string]SettingIntegrity{"update-check": SettingRecorded})
	editSettingsFile(t, path, func(values map[string]any) { values["crash-reports"] = "always" })
	wantIntegrity(t, path, map[string]SettingIntegrity{"crash-reports": SettingChangedOutside})

	saveSetting(t, path, "display-animation", "on")
	wantIntegrity(t, path, map[string]SettingIntegrity{
		"update-check": SettingUnverified, "crash-reports": SettingUnverified,
		"display-animation": SettingRecorded, "web-auto-open": SettingUnsaved,
	})
	p, err := settingscatalog.ReadPreferences(path)
	if err != nil || len(p.Changes) != preferenceHistory {
		t.Fatalf("the file keeps %d records, this check expects %d: %v", len(p.Changes), preferenceHistory, err)
	}
	// Removed records are not records Marshal dropped.
	p.Changes = p.Changes[50:]
	if got := CheckSavedSetting(p, "update-check"); got != SettingChangedOutside {
		t.Fatalf("a value whose records were taken out is %q", got)
	}
}

func TestSettingIntegrityOfTheCodexHome(t *testing.T) {
	path := filepath.Join(t.TempDir(), "preferences.json")
	labels := []string{"~/.codex-2", "~/.codex-3"}
	choose := func(label string) {
		t.Helper()
		p, err := settingscatalog.ReadPreferences(path)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := settingscatalog.ApplyListedCodexHome(path, label, "owner", p.Revision, labels); err != nil {
			t.Fatal(err)
		}
	}
	want := func(state SettingIntegrity) {
		t.Helper()
		wantIntegrity(t, path, map[string]SettingIntegrity{"codex-home": state})
	}
	choose("~/.codex-2")
	want(SettingRecorded)
	choose("~/.codex-3")
	want(SettingRecorded)

	// Another home is switched on by hand and the chosen one off.
	editSettingsFile(t, path, func(values map[string]any) {
		values["codex-home:~/.codex-2"], values["codex-home:~/.codex-3"] = "on", "off"
	})
	want(SettingChangedOutside)
	choose("~/.codex-2")
	want(SettingRecorded)

	// Only switched off: Marshal is back at the home it was started with.
	editSettingsFile(t, path, func(values map[string]any) { values["codex-home:~/.codex-2"] = "off" })
	want(SettingChangedOutside)
	choose(settingscatalog.CodexHomeStart)
	want(SettingRecorded)

	// The choice stays the owner's while its records are cut one by one.
	choose("~/.codex-3")
	for i := 0; i < preferenceHistory+2; i++ {
		saveSetting(t, path, "display-animation", []string{"on", "off"}[i%2])
		p, err := settingscatalog.ReadPreferences(path)
		if err != nil {
			t.Fatal(err)
		}
		if got := CheckSavedSetting(p, "codex-home"); got == SettingChangedOutside {
			t.Fatalf("the owner's choice is called an outside change at revision %d", p.Revision)
		}
	}
	want(SettingUnverified)
}

// Every setting kept in a file must be answered, a later one included.
func TestSettingIntegrityCoversEveryFileSetting(t *testing.T) {
	covered := 0
	for _, r := range settingscatalog.Registry() {
		if r.Place != settingscatalog.PlaceUser && r.Place != settingscatalog.PlaceProjectFile {
			continue
		}
		covered++
		key := r.Key
		if key == settingscatalog.CodexHomeKey {
			key += ":~/.codex-2"
		}
		p := settingscatalog.Preferences{Revision: 1, Values: map[string]string{key: "on"},
			Changes: []settingscatalog.PreferenceChange{{ID: "a1", Key: key, New: "on", Actor: "owner", Revision: 1}}}
		if got := CheckSavedSetting(p, r.Key); got != SettingRecorded {
			t.Errorf("%s with its record is %q", r.Key, got)
		}
		p.Values[key] = "off"
		if got := CheckSavedSetting(p, r.Key); got != SettingChangedOutside {
			t.Errorf("%s edited by hand is %q", r.Key, got)
		}
	}
	if covered < 14 {
		t.Fatalf("only %d settings are kept in files", covered)
	}
}

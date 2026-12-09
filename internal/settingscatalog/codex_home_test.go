package settingscatalog

import (
	"path/filepath"
	"testing"
)

// The owner setting codex-home takes a home MARSHAL lists (or "start") and
// refuses anything else, a path and an unlisted home included; a refused
// value leaves the saved choice as it was, and a new choice replaces the
// old one.
func TestCodexHomeSettingSelectsListedHomeAndRefusesOther(t *testing.T) {
	SetCodexHomeLister(func() []string { return []string{"~/.codex", "~/.codex-5"} })
	t.Cleanup(func() { SetCodexHomeLister(nil) })
	path := filepath.Join(t.TempDir(), "preferences.json")

	if got := CodexHomePreference(Preferences{}); got != CodexHomeStart {
		t.Fatalf("default = %q, want %q", got, CodexHomeStart)
	}
	p, err := ApplyCodexHome(path, "~/.codex-5", "owner", 0)
	if err != nil {
		t.Fatalf("a listed home was refused: %v", err)
	}
	if got := CodexHomePreference(p); got != "~/.codex-5" {
		t.Fatalf("saved = %q", got)
	}
	for _, bad := range []string{"~/.codex-9", "/home/owner/.codex-5", "", "owner@example.com", "START"} {
		if _, err = ApplyCodexHome(path, bad, "owner", p.Revision); err == nil {
			t.Fatalf("%q was accepted; it is not a listed home", bad)
		}
		after, readErr := ReadPreferences(path)
		if readErr != nil || CodexHomePreference(after) != "~/.codex-5" || after.Revision != p.Revision {
			t.Fatalf("refusing %q changed the saved choice: %+v, %v", bad, after, readErr)
		}
	}
	found := false
	for _, r := range UserRows(p, func(string) string { return "" }) {
		if r.Key == CodexHomeKey {
			found = true
			if r.Value != "~/.codex-5" || r.Effective != "~/.codex-5" || r.Scope != "user" || r.Source != "saved user preference" || r.Help != CodexHomeHelp {
				t.Fatalf("row = %+v", r)
			}
		}
	}
	if !found {
		t.Fatal("no codex-home row among the user settings")
	}

	// Another listed home replaces the choice; the file read back agrees.
	if p, err = ApplyCodexHome(path, "~/.codex", "owner", p.Revision); err != nil || CodexHomePreference(p) != "~/.codex" {
		t.Fatalf("second choice: %q, %v", CodexHomePreference(p), err)
	}
	after, err := ReadPreferences(path)
	if err != nil || CodexHomePreference(after) != "~/.codex" || after.Revision != p.Revision {
		t.Fatalf("saved file = %+v, %v", after, err)
	}
	on := 0
	for _, value := range after.Values {
		if value == "on" {
			on++
		}
	}
	if on != 1 {
		t.Fatalf("%d homes are recorded as chosen, want one: %+v", on, after.Values)
	}
	if p, err = ApplyCodexHome(path, CodexHomeStart, "owner", p.Revision); err != nil || CodexHomePreference(p) != CodexHomeStart {
		t.Fatalf("start was refused: %v", err)
	}

	// With no list of homes nothing but "start" can be chosen.
	SetCodexHomeLister(nil)
	if _, err = ApplyCodexHome(path, "~/.codex-5", "owner", p.Revision); err == nil {
		t.Fatal("a home was accepted while none is listed")
	}
	if err = ValidateCodexHome(CodexHomeStart, nil); err != nil {
		t.Fatalf("start refused without a list: %v", err)
	}
}

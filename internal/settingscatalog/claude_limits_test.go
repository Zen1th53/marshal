package settingscatalog

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func claudeLimitsRow(t *testing.T, p Preferences, env map[string]string) Row {
	t.Helper()
	for _, r := range UserRows(p, func(k string) string { return env[k] }) {
		if r.Key == ReadClaudeLimitsKey {
			return r
		}
	}
	t.Fatal("no row for the Claude limit read")
	return Row{}
}

func TestClaudeLimitsReadIsTheOwnersSwitch(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("XDG_CONFIG_HOME", home)
	path, err := PreferencesPath()
	if err != nil {
		t.Fatal(err)
	}
	if !ClaudeLimitsReadAllowed() {
		t.Fatal("the read is off without a saved choice")
	}
	for _, actor := range []string{"", "planner", "marshal"} {
		if _, err := ApplyPreference(path, ReadClaudeLimitsKey, "off", actor, 0); err == nil {
			t.Fatalf("%q changed the owner's switch", actor)
		}
	}
	if _, err := ApplyPreference(path, ReadClaudeLimitsKey, "maybe", "owner", 0); err == nil {
		t.Fatal("accepted a value other than on or off")
	}
	saved, err := ApplyPreference(path, ReadClaudeLimitsKey, "off", "owner", 0)
	if err != nil || ClaudeLimitsReadAllowed() {
		t.Fatalf("off was not kept: %v", err)
	}
	if _, err := ApplyPreference(path, ReadClaudeLimitsKey, "on", "planner", saved.Revision); err == nil || ClaudeLimitsReadAllowed() {
		t.Fatalf("someone else turned the read on again: %v", err)
	}
	if _, err := ApplyPreference(path, ReadClaudeLimitsKey, "on", "owner", saved.Revision); err != nil || !ClaudeLimitsReadAllowed() {
		t.Fatalf("the owner cannot turn it on again: %v", err)
	}
}

// Preferences saved before the switch existed keep every value, and the read
// goes on as before.
func TestClaudeLimitsReadKeepsOldPreferences(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("XDG_CONFIG_HOME", home)
	path, err := PreferencesPath()
	if err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	old := `{"revision":2,"values":{"update-check":"off","thermal-trigger":"80","thermal-release":"70"},"changes":[]}`
	if err := os.WriteFile(path, []byte(old), 0o600); err != nil {
		t.Fatal(err)
	}
	if !ClaudeLimitsReadAllowed() {
		t.Fatal("an existing user lost the read")
	}
	saved, err := ApplyPreference(path, ReadClaudeLimitsKey, "off", "owner", 2)
	if err != nil {
		t.Fatal(err)
	}
	for key, want := range map[string]string{"update-check": "off", "thermal-trigger": "80", "thermal-release": "70", ReadClaudeLimitsKey: "off"} {
		if got := Preference(saved, key); got != want {
			t.Errorf("%s = %q, want %q", key, got, want)
		}
	}
	// A file that cannot be read may hold "off": the sign-in stays unread.
	if err := os.WriteFile(path, []byte(`{"values":`), 0o600); err != nil {
		t.Fatal(err)
	}
	if ClaudeLimitsReadAllowed() {
		t.Fatal("a damaged file turned the read on")
	}
}

func TestClaudeLimitsRowSaysWhatIsRead(t *testing.T) {
	r := claudeLimitsRow(t, Preferences{}, nil)
	if r.Value != "on" || r.Effective != "on" || !r.OwnerOnly || r.Scope != "user" {
		t.Fatalf("row = %+v", r)
	}
	for _, say := range []string{"your Claude sign-in", "never shows or logs the token", "off: Marshal does not make this read"} {
		if !strings.Contains(r.Help, say) {
			t.Errorf("the row does not say %q: %s", say, r.Help)
		}
	}
	if r := claudeLimitsRow(t, Preferences{Values: map[string]string{ReadClaudeLimitsKey: "off"}}, nil); r.Value != "off" || r.Effective != "off" || r.Source != "saved user preference" {
		t.Fatalf("off row = %+v", r)
	}
	if r := claudeLimitsRow(t, Preferences{}, map[string]string{"MARSHAL_NO_USAGE_PROBES": "1"}); r.Value != "on" || r.Effective != "off" || r.Source != "launch environment" {
		t.Fatalf("row with probes off = %+v", r)
	}
}

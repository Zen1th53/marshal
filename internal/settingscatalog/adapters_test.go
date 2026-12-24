package settingscatalog

import (
	"os"
	"path/filepath"
	"slices"
	"testing"
)

func TestAdapterSettings(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("HOME", dir)
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(dir, ".config"))
	if !AdapterWanted("claude") || !AdapterWanted("codex") || !AdapterFollowsRegistry("claude") || !AdapterFollowsRegistry("codex") {
		t.Fatal("both adapters are used and follow the registry until the owner decides otherwise")
	}
	if AdapterWanted("agy") || AdapterFollowsRegistry("agy") {
		t.Error("another provider has no adapter")
	}
	path, err := PreferencesPath()
	if err != nil {
		t.Fatal(err)
	}
	revision := int64(0)
	set := func(key, value string) {
		t.Helper()
		p, err := ApplyPreference(path, key, value, "owner", revision)
		if err != nil {
			t.Fatal(err)
		}
		revision = p.Revision
	}
	if AdapterRequired {
		if _, err := ApplyPreference(path, CodexAdapterKey, "off", "owner", revision); err == nil {
			t.Error("the adapter can still be turned off")
		}
		// An earlier version saved it. It is read without an error and does nothing.
		if err := os.WriteFile(path, []byte(`{"revision":1,"values":{"codex-adapter":"off"},"changes":[]}`), 0o600); err != nil {
			t.Fatal(err)
		}
		revision = 1
		if p, err := ReadPreferences(path); err != nil || Preference(p, CodexAdapterKey) != "off" {
			t.Errorf("the saved value: %v", err)
		}
		if slices.ContainsFunc(UserRows(Preferences{}, func(string) string { return "" }), func(r Row) bool { return r.Key == CodexAdapterKey }) {
			t.Error("the switch is still shown")
		}
	} else {
		set(CodexAdapterKey, "off")
	}
	set(ClaudeAdapterUpdatesKey, AdapterUpdatesTested)
	if AdapterWanted("codex") != AdapterRequired || !AdapterWanted("claude") || AdapterFollowsRegistry("claude") || !AdapterFollowsRegistry("codex") {
		t.Error("a saved choice counts for its own provider only")
	}
	for _, key := range AdapterKeys() {
		if _, err := ApplyPreference(path, key, AdapterValues(key)[1], "marshal", revision); err == nil {
			t.Errorf("%s was changed by somebody else than the owner", key)
		}
		if _, err := ApplyPreference(path, key, "sometimes", "owner", revision); err == nil {
			t.Errorf("%s took a value it does not have", key)
		}
	}
	if err := os.WriteFile(path, []byte("{broken"), 0o600); err != nil {
		t.Fatal(err)
	}
	if AdapterWanted("claude") != AdapterRequired || AdapterFollowsRegistry("codex") {
		t.Error("a choice that cannot be read must not download anything")
	}
}

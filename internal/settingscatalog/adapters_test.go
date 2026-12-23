package settingscatalog

import (
	"os"
	"path/filepath"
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
	set(CodexAdapterKey, "off")
	set(ClaudeAdapterUpdatesKey, AdapterUpdatesTested)
	if AdapterWanted("codex") || !AdapterWanted("claude") || AdapterFollowsRegistry("claude") || !AdapterFollowsRegistry("codex") {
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
	if AdapterWanted("claude") || AdapterFollowsRegistry("codex") {
		t.Error("a choice that cannot be read must not download anything")
	}
}

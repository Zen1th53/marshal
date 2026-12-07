package settingscatalog

import (
	"path/filepath"
	"strings"
	"testing"
)

func TestCrashReportsPreference(t *testing.T) {
	path := filepath.Join(t.TempDir(), "preferences.json")
	p, err := ReadPreferences(path)
	if err != nil || Preference(p, CrashReportsKey) != CrashReportsAsk {
		t.Fatalf("default = %q, %v", Preference(p, CrashReportsKey), err)
	}
	for _, bad := range []string{"on", "off", "yes", "once", "", "30"} {
		if _, err := ApplyPreference(path, CrashReportsKey, bad, "owner", 0); err == nil {
			t.Fatalf("%q accepted", bad)
		}
	}
	rev := int64(0)
	for _, value := range []string{CrashReportsAlways, CrashReportsNever, CrashReportsAsk} {
		next, err := ApplyPreference(path, CrashReportsKey, value, "owner", rev)
		if err != nil {
			t.Fatalf("%s: %v", value, err)
		}
		rev = next.Revision
		saved, err := ReadPreferences(path)
		if err != nil || Preference(saved, CrashReportsKey) != value {
			t.Fatalf("saved %q, %v", Preference(saved, CrashReportsKey), err)
		}
		if c := saved.Changes[len(saved.Changes)-1]; c.Key != CrashReportsKey || c.New != value || c.Actor != "owner" {
			t.Fatalf("change = %+v", c)
		}
	}
}

func TestCrashReportsUserRow(t *testing.T) {
	p := Preferences{Values: map[string]string{CrashReportsKey: CrashReportsAlways}}
	find := func(env map[string]string) Row {
		for _, r := range UserRows(p, func(k string) string { return env[k] }) {
			if r.Key == CrashReportsKey {
				return r
			}
		}
		t.Fatal("no crash-reports row")
		return Row{}
	}
	r := find(nil)
	if r.Value != "always" || r.Effective != "always" || r.Scope != "user" || r.Source != "saved user preference" || r.Help != CrashReportsHelp {
		t.Fatalf("row = %+v", r)
	}
	for _, off := range []string{"off", "OFF", " none ", "disabled", "0", "false"} {
		r = find(map[string]string{"MARSHAL_CLOUD_ENDPOINT": off})
		if r.Effective != "off" || r.Source != "launch environment" || r.Value != "always" {
			t.Fatalf("%q: row = %+v", off, r)
		}
	}
	if r = find(map[string]string{"MARSHAL_CLOUD_ENDPOINT": "https://example.test"}); r.Effective != "always" {
		t.Fatalf("custom endpoint: %+v", r)
	}
	// The wording names what is sent and what never is.
	for _, word := range []string{"Marshal Community Cloud", "stack", "Never file paths", "prompts", "installation ID", "MARSHAL_CLOUD_ENDPOINT=off"} {
		if !strings.Contains(CrashReportsHelp, word) {
			t.Errorf("help lacks %q", word)
		}
	}
}

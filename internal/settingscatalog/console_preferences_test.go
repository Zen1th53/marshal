package settingscatalog

import (
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"
)

func TestConsolePreferenceRoundTrip(t *testing.T) {
	path := filepath.Join(t.TempDir(), "preferences.json")
	old, err := ApplyPreference(path, "display-theme", "light", "owner", 0)
	if err != nil {
		t.Fatal(err)
	}
	c, err := ConsolePreferenceFor(old)
	if err != nil || c.Advanced || c.Version != 1 || !reflect.DeepEqual(c, DefaultConsolePreference()) {
		t.Fatalf("old file: %+v, %v", c, err)
	}
	c.Advanced = true
	slices.Reverse(c.Layout)
	c.Layout[0].Enabled = true
	c.Layout[len(c.Layout)-1].Enabled = false
	next, err := ApplyConsolePreference(path, c, "owner", old.Revision)
	if err != nil {
		t.Fatal(err)
	}
	if next.Revision != 2 || len(next.Changes) != 2 || !reflect.DeepEqual(next.Changes[0], old.Changes[0]) || next.Values["display-theme"] != "light" {
		t.Fatalf("lost unrelated preferences: %+v", next)
	}
	change := next.Changes[1]
	if change.Key != ConsolePreferenceKey || change.Old != Preference(old, ConsolePreferenceKey) || change.New != next.Values[ConsolePreferenceKey] || change.Actor != "owner" || change.Revision != 2 {
		t.Fatalf("receipt: %+v", change)
	}
	saved, err := ReadPreferences(path)
	if err != nil {
		t.Fatal(err)
	}
	got, err := ConsolePreferenceFor(saved)
	if err != nil || !reflect.DeepEqual(got, c) {
		t.Fatalf("restart: %+v, %v", got, err)
	}
	got.Advanced = false
	if _, err := ApplyConsolePreference(path, got, "owner", saved.Revision); err != nil {
		t.Fatal(err)
	}
	saved, err = ApplyPreference(path, "notifications", "off", "owner", 3)
	if err != nil {
		t.Fatal(err)
	}
	got, err = ConsolePreferenceFor(saved)
	if err != nil || got.Advanced || !slices.Equal(got.Layout, c.Layout) {
		t.Fatalf("lost custom layout: %+v, %v", got, err)
	}
}

func TestConsolePreferenceRejectsDamagedRecords(t *testing.T) {
	valid := Preference(Preferences{}, ConsolePreferenceKey)
	for name, raw := range map[string]string{
		"empty":           "",
		"truncated":       valid[:len(valid)-1],
		"trailing":        valid + "{}",
		"unknown version": strings.Replace(valid, `"version":1`, `"version":2`, 1),
		"missing version": strings.Replace(valid, `"version":1,`, "", 1),
		"unknown ID":      strings.Replace(valid, `"mode"`, `"other"`, 1),
		"duplicate ID":    strings.Replace(valid, `"mode"`, `"time"`, 1),
		"missing segment": strings.Replace(valid, `{"id":"mode","enabled":true},`, "", 1),
		"missing switch":  strings.Replace(valid, `,"enabled":true`, "", 1),
		"null switch":     strings.Replace(valid, `"advanced":false`, `"advanced":null`, 1),
		"unknown field":   strings.Replace(valid, `"version":1`, `"version":1,"preset":"other"`, 1),
	} {
		t.Run(name, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "preferences.json")
			if _, err := ApplyPreference(path, ConsolePreferenceKey, raw, "owner", 0); err == nil {
				t.Fatal("accepted invalid write")
			}
			p := Preferences{Values: map[string]string{ConsolePreferenceKey: raw}}
			c, err := ConsolePreferenceFor(p)
			if err == nil || !reflect.DeepEqual(c, DefaultConsolePreference()) {
				t.Fatalf("unsafe fallback: %+v, %v", c, err)
			}
			data, err := json.Marshal(p)
			if err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(path, data, 0600); err != nil {
				t.Fatal(err)
			}
			if _, err := ApplyConsolePreference(path, c, "owner", 0); err == nil {
				t.Fatal("overwrote unreadable preference")
			}
			assertConsoleFile(t, path, string(data))
		})
	}
}

func TestConsolePreferenceDeniedAndStale(t *testing.T) {
	path := filepath.Join(t.TempDir(), "user", "preferences.json")
	c := DefaultConsolePreference()
	c.Advanced = true
	for _, actor := range []string{"", "visitor", "marshal"} {
		if _, err := ApplyConsolePreference(path, c, actor, 0); err == nil {
			t.Fatalf("allowed %q", actor)
		}
	}
	if _, err := os.Stat(filepath.Dir(path)); !os.IsNotExist(err) {
		t.Fatalf("denied edit created directory: %v", err)
	}
	if _, err := ApplyConsolePreference(path, c, "owner", 0); err != nil {
		t.Fatal(err)
	}
	before, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := ApplyConsolePreference(path, DefaultConsolePreference(), "owner", 0); err == nil {
		t.Fatal("stale client saved")
	}
	if _, err := ApplyConsolePreference(filepath.Join(path, "preferences.json"), c, "owner", 0); err == nil {
		t.Fatal("write through file succeeded")
	}
	assertConsoleFile(t, path, string(before))
}

func assertConsoleFile(t *testing.T, path, want string) {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil || string(data) != want {
		t.Fatalf("preference file changed or unreadable: %v", err)
	}
}

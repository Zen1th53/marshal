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

func TestConsolePreferenceTrailingJSONWhitespace(t *testing.T) {
	valid := Preference(Preferences{}, ConsolePreferenceKey)
	got, err := decodeConsolePreference(valid + " \t\r\n")
	if err != nil || !reflect.DeepEqual(got, DefaultConsolePreference()) {
		t.Fatalf("trailing JSON whitespace: %+v, %v", got, err)
	}
}

func TestConsolePreferenceRejectsDamagedRecords(t *testing.T) {
	valid := Preference(Preferences{}, ConsolePreferenceKey)
	for name, raw := range map[string]string{
		"empty":              "",
		"truncated":          valid[:len(valid)-1],
		"trailing":           valid + "{}",
		"trailing NBSP":      valid + "\u00a0",
		"trailing VT":        valid + "\v",
		"duplicate version":  strings.Replace(valid, `"version":1`, `"version":2,"version":1`, 1),
		"duplicate advanced": strings.Replace(valid, `"advanced":false`, `"advanced":true,"advanced":false`, 1),
		"duplicate layout":   strings.Replace(valid, `"layout":`, `"layout":[],"layout":`, 1),
		"duplicate id field": strings.Replace(valid, `"id":"mode"`, `"id":"other","id":"mode"`, 1),
		"duplicate enabled":  strings.Replace(valid, `"enabled":true`, `"enabled":false,"enabled":true`, 1),
		"escaped duplicate":  strings.Replace(valid, `"id":"mode"`, `"i\u0064":"mode","id":"mode"`, 1),
		"case alias":         strings.Replace(valid, `"version":1`, `"Version":2,"version":1`, 1),
		"unknown version":    strings.Replace(valid, `"version":1`, `"version":2`, 1),
		"missing version":    strings.Replace(valid, `"version":1,`, "", 1),
		"unknown ID":         strings.Replace(valid, `"mode"`, `"other"`, 1),
		"duplicate ID":       strings.Replace(valid, `"mode"`, `"time"`, 1),
		"missing segment":    strings.Replace(valid, `{"id":"mode","enabled":true},`, "", 1),
		"missing switch":     strings.Replace(valid, `,"enabled":true`, "", 1),
		"null switch":        strings.Replace(valid, `"advanced":false`, `"advanced":null`, 1),
		"unknown field":      strings.Replace(valid, `"version":1`, `"version":1,"preset":"other"`, 1),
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

func TestConsoleDisplayChanges(t *testing.T) {
	path := filepath.Join(t.TempDir(), "preferences.json")
	c := DefaultConsolePreference()
	c.Advanced = true
	if _, err := ApplyConsolePreference(path, c, "owner", 0); err != nil {
		t.Fatal(err)
	}
	c.Layout[0], c.Layout[1] = c.Layout[1], c.Layout[0]
	if _, err := ApplyConsolePreference(path, c, "owner", 1); err != nil {
		t.Fatal(err)
	}
	if _, err := ApplyPreference(path, "display-theme", "light", "owner", 2); err != nil {
		t.Fatal(err)
	}
	p, err := ReadPreferences(path)
	if err != nil {
		t.Fatal(err)
	}
	raw := slices.Clone(p.Changes)
	got := p.DisplayChanges()
	if len(got) != 3 || got[0].Old != "Advanced off" || got[0].New != "Advanced on" ||
		got[1].Old != "Position 1: mode on (+1 more)" || got[1].New != "Position 1: engine on (+1 more)" ||
		got[2].Old != "default" || got[2].New != "light" {
		t.Fatalf("display receipts: %+v", got)
	}
	for i, r := range raw {
		if got[i].Actor != r.Actor || got[i].Revision != r.Revision || got[i].ID != r.ID || got[i].Key != r.Key || got[i].At != r.At {
			t.Fatalf("changed audit metadata: %+v", got[i])
		}
	}
	if !slices.Equal(p.Changes, raw) || raw[0].Old != Preference(Preferences{}, ConsolePreferenceKey) ||
		raw[0].New != raw[1].Old || raw[1].New != p.Values[ConsolePreferenceKey] {
		t.Fatal("lost full audit history")
	}
	p.Changes[0].Old = "damaged"
	if change := p.DisplayChanges()[0]; change.Old != "details unavailable" || change.New != "details unavailable" {
		t.Fatalf("exposed unreadable receipt: %+v", change)
	}
}

func TestConsoleDisplayHistoryFrameSize(t *testing.T) {
	path := filepath.Join(t.TempDir(), "preferences.json")
	c := DefaultConsolePreference()
	c.Advanced = true
	p, err := ApplyConsolePreference(path, c, "owner", 0)
	if err != nil {
		t.Fatal(err)
	}
	for len(p.Changes) < 100 {
		change := p.Changes[len(p.Changes)-1]
		change.Revision++
		change.Old, change.New = change.New, change.Old
		p.Changes = append(p.Changes, change)
	}
	// Measure the settings payload that the Web frame embeds directly.
	data, err := json.Marshal(Snapshot{Changes: p.DisplayChanges()})
	if err != nil {
		t.Fatal(err)
	}
	t.Logf("100 receipts in settings frame: %d bytes", len(data))
	if len(data) > 22000 || strings.Contains(string(data), "layout") || strings.Count(string(data), "Advanced on") != 100 {
		t.Fatalf("expected 100 compact receipts, got %d bytes", len(data))
	}
}

func TestConsolePreferenceBackdrop(t *testing.T) {
	path := filepath.Join(t.TempDir(), "preferences.json")
	legacy := Preference(Preferences{}, ConsolePreferenceKey)
	if strings.Contains(legacy, "hideDots") {
		t.Fatal("expected legacy encoding for defaults")
	}
	for _, field := range []string{`"hideDots":null`, `"hideDots":0`, `"hideDots":"true"`, `"hideDots":true,"hideDots":false`, `"HideDots":false`} {
		if _, err := decodeConsolePreference("{" + field + "," + legacy[1:]); err == nil {
			t.Errorf("accepted %s", field)
		}
	}
	c, err := decodeConsolePreference(legacy)
	if err != nil || c.HideDots {
		t.Fatalf("legacy: %+v %v", c, err)
	}
	c.Advanced = true
	slices.Reverse(c.Layout)
	saved, err := ApplyConsolePreference(path, c, "owner", 0)
	if err != nil {
		t.Fatal(err)
	}
	for _, hide := range []bool{true, false} {
		c.HideDots = hide
		if _, err := ApplyConsolePreference(path, c, "owner", saved.Revision); err != nil {
			t.Fatal(err)
		}
		saved, err = ReadPreferences(path)
		if err != nil {
			t.Fatal(err)
		}
		got, err := ConsolePreferenceFor(saved)
		if err != nil || !reflect.DeepEqual(got, c) {
			t.Fatalf("restart: %+v %v", got, err)
		}
		changes := saved.DisplayChanges()
		last := changes[len(changes)-1]
		before, after := "Dotted backdrop on", "Dotted backdrop off"
		if !hide {
			before, after = after, before
		}
		if last.Old != before || last.New != after {
			t.Fatalf("receipt: %+v", last)
		}
	}
}

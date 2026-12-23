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

// Records as saved before the speed and reset elements existed.
const (
	olderDefaultLayout = `[{"id":"mode","enabled":true},{"id":"engine","enabled":true},{"id":"path","enabled":true},{"id":"branch","enabled":true},{"id":"plan","enabled":true},{"id":"task","enabled":true},{"id":"limits","enabled":true},{"id":"host","enabled":true},{"id":"ctx","enabled":false},{"id":"tokens","enabled":false},{"id":"time","enabled":false}]`
	olderCustomLayout  = `[{"id":"time","enabled":true},{"id":"mode","enabled":false},{"id":"engine","enabled":true},{"id":"limits","enabled":true},{"id":"path","enabled":false},{"id":"branch","enabled":true},{"id":"plan","enabled":false},{"id":"task","enabled":false},{"id":"ctx","enabled":true},{"id":"tokens","enabled":false},{"id":"host","enabled":true}]`
)

func olderRecord(layout string) string {
	return `{"version":1,"advanced":true,"hideDots":true,"layout":` + layout + `}`
}

func layoutText(layout []StatusSegment) string {
	var out []string
	for _, s := range layout {
		if s.Enabled {
			out = append(out, "+"+s.ID)
		} else {
			out = append(out, s.ID)
		}
	}
	return strings.Join(out, " ")
}

func TestConsolePreferenceOlderLayouts(t *testing.T) {
	const newDefault = "+mode +engine +path +branch +plan +task +limits +rate +host ctx tokens resets turn time"
	swapped := strings.Replace(olderDefaultLayout, `{"id":"ctx","enabled":false},{"id":"tokens","enabled":false}`, `{"id":"tokens","enabled":false},{"id":"ctx","enabled":false}`, 1)
	turnedOff := strings.TrimSuffix(olderDefaultLayout, "]") + `,{"id":"rate","enabled":false},{"id":"resets","enabled":false}]`
	oneAdded := strings.TrimSuffix(olderDefaultLayout, "]") + `,{"id":"resets","enabled":true}]`
	const kept = "+mode +engine +path +branch +plan +task +limits +host "
	for _, tc := range []struct{ name, layout, want string }{
		{"custom", olderCustomLayout, "+time mode +engine +limits path +branch plan task +ctx tokens +host rate resets turn"},
		{"exact earlier default", olderDefaultLayout, newDefault},
		{"default with moved hidden rows", swapped, kept + "tokens ctx time rate resets turn"},
		{"both elements switched off", turnedOff, kept + "ctx tokens time rate resets turn"},
		{"one element present", oneAdded, kept + "ctx tokens time +resets rate turn"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			data, err := json.Marshal(Preferences{Revision: 4, Values: map[string]string{ConsolePreferenceKey: olderRecord(tc.layout)}})
			if err != nil {
				t.Fatal(err)
			}
			path := filepath.Join(t.TempDir(), "preferences.json")
			if err := os.WriteFile(path, data, 0600); err != nil {
				t.Fatal(err)
			}
			p, err := ReadPreferences(path)
			if err != nil {
				t.Fatal(err)
			}
			c, err := ConsolePreferenceFor(p)
			if err != nil || !c.Advanced || !c.HideDots || layoutText(c.Layout) != tc.want {
				t.Fatalf("%+v %q, %v", c, layoutText(c.Layout), err)
			}
			assertConsoleFile(t, path, string(data))

			// The next edit writes every segment and reads back the same.
			c.Advanced = false
			saved, err := ApplyConsolePreference(path, c, "owner", 4)
			if err != nil {
				t.Fatal(err)
			}
			if n := strings.Count(saved.Values[ConsolePreferenceKey], `"id":`); n != len(StatusIDs()) || !strings.Contains(saved.Values[ConsolePreferenceKey], `"version":1`) {
				t.Fatalf("saved %d segments: %s", n, saved.Values[ConsolePreferenceKey])
			}
			again, err := ConsolePreferenceFor(saved)
			if err != nil || !reflect.DeepEqual(again, c) {
				t.Fatalf("reread: %+v, %v", again, err)
			}
			changes := saved.DisplayChanges()
			if last := changes[len(changes)-1]; last.Old != "Advanced on" || last.New != "Advanced off" {
				t.Fatalf("receipt: %+v", last)
			}
		})
	}
}

func TestConsolePreferenceOlderLayoutsRefused(t *testing.T) {
	for name, layout := range map[string]string{
		"duplicate":            strings.Replace(olderCustomLayout, `"id":"host"`, `"id":"time"`, 1),
		"unknown":              strings.Replace(olderCustomLayout, `"id":"host"`, `"id":"cost"`, 1),
		"missing":              strings.Replace(olderCustomLayout, `,{"id":"host","enabled":true}`, "", 1),
		"new one replaces old": strings.Replace(olderCustomLayout, `"id":"host"`, `"id":"rate"`, 1),
		"new one repeated":     strings.TrimSuffix(olderCustomLayout, "]") + `,{"id":"rate","enabled":true},{"id":"rate","enabled":true}]`,
		"empty":                "[]",
	} {
		c, err := ConsolePreferenceFor(Preferences{Values: map[string]string{ConsolePreferenceKey: olderRecord(layout)}})
		if err == nil || !reflect.DeepEqual(c, DefaultConsolePreference()) {
			t.Errorf("%s: %+v, %v", name, c, err)
		}
	}
}

// History describes what the owner changed at the time. The current default
// must not appear in receipts written before it existed.
func TestConsoleDisplayChangesOlderRecords(t *testing.T) {
	withCtx := strings.Replace(olderDefaultLayout, `{"id":"ctx","enabled":false}`, `{"id":"ctx","enabled":true}`, 1)
	p := Preferences{Changes: []PreferenceChange{{Key: ConsolePreferenceKey, Old: olderRecord(olderDefaultLayout), New: olderRecord(withCtx)}}}
	if got := p.DisplayChanges()[0]; got.Old != "Position 9: ctx off" || got.New != "Position 9: ctx on" {
		t.Fatalf("receipt: %+v", got)
	}
}

// A layout this version cannot read stays as it is until the owner resets it,
// and the reset keeps a copy.
func TestConsoleResetKeepsACopyOfADamagedLayout(t *testing.T) {
	path := filepath.Join(t.TempDir(), "preferences.json")
	const damaged = `{"version":9,"layout":"from a later version"}`
	data, err := json.Marshal(Preferences{Revision: 4, Values: map[string]string{ConsolePreferenceKey: damaged, "display-theme": "light"}})
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, data, 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := ApplyConsolePreference(path, DefaultConsolePreference(), "owner", 4); err == nil {
		t.Fatal("an ordinary edit replaced a layout that cannot be read")
	}
	if _, err := ApplyPreference(path, ConsolePreferenceKey, ConsolePreferenceReset, "Marshal", 4); err == nil {
		t.Fatal("somebody else than the owner reset the layout")
	}
	next, err := ApplyPreference(path, ConsolePreferenceKey, ConsolePreferenceReset, "owner", 4)
	if err != nil {
		t.Fatal(err)
	}
	if got, err := ConsolePreferenceFor(next); err != nil || !reflect.DeepEqual(got, DefaultConsolePreference()) {
		t.Fatalf("after the reset: %+v, %v", got, err)
	}
	if next.Values["display-theme"] != "light" {
		t.Fatal("the reset changed another preference")
	}
	if kept, err := os.ReadFile(DamagedConsolePath(path, 4)); err != nil || string(kept) != damaged {
		t.Fatalf("kept copy = %q, %v", kept, err)
	}
	if _, err := ApplyConsolePreference(path, DefaultConsolePreference(), "owner", next.Revision); err != nil {
		t.Fatalf("an edit after the reset: %v", err)
	}
}

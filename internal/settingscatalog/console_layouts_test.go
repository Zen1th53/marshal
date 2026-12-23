package settingscatalog

import (
	"encoding/json"
	"path/filepath"
	"reflect"
	"slices"
	"testing"
)

func savedLayout(t *testing.T, layout []StatusSegment) Preferences {
	t.Helper()
	raw, err := json.Marshal(ConsolePreference{Version: 1, Layout: layout})
	if err != nil {
		t.Fatal(err)
	}
	return Preferences{Values: map[string]string{ConsolePreferenceKey: string(raw)}}
}

// A record that lacks one element, as one from before that element existed,
// keeps the owner's order and switches. The element is added last and off.
func TestConsoleLayoutWithoutOneElement(t *testing.T) {
	if len(StatusIDs()) != 14 {
		t.Fatalf("%d elements: look at the layouts here again", len(StatusIDs()))
	}
	custom := StatusLayout("time", "turn", "rate", "resets", "mode")
	for name, full := range map[string][]StatusSegment{"custom": custom, "today's Default": DefaultConsolePreference().Layout} {
		for _, id := range addedStatusIDs {
			t.Run(name+" without "+id, func(t *testing.T) {
				layout := slices.DeleteFunc(slices.Clone(full), func(s StatusSegment) bool { return s.ID == id })
				if len(layout) != 13 {
					t.Fatalf("%d elements", len(layout))
				}
				c, err := ConsolePreferenceFor(savedLayout(t, layout))
				if want := append(layout, StatusSegment{id, false}); err != nil || !slices.Equal(c.Layout, want) {
					t.Fatalf("read %+v, %v\nwant %+v", c.Layout, err, want)
				}
			})
		}
	}
}

// Saving the Default is a choice like any other: it reads back the same, and
// its receipt names only what the owner changed.
func TestConsoleLayoutEqualToTheDefault(t *testing.T) {
	want := DefaultConsolePreference()
	c, err := ConsolePreferenceFor(savedLayout(t, want.Layout))
	if err != nil || !reflect.DeepEqual(c, want) {
		t.Fatalf("read %+v, %v", c, err)
	}
	path := filepath.Join(t.TempDir(), "preferences.json")
	if _, err := ApplyConsolePreference(path, want, "owner", 0); err != nil {
		t.Fatal(err)
	}
	c.Advanced = true
	saved, err := ApplyConsolePreference(path, c, "owner", 1)
	if err != nil {
		t.Fatal(err)
	}
	if got, err := ConsolePreferenceFor(saved); err != nil || !reflect.DeepEqual(got, c) {
		t.Fatalf("saved %+v, %v", got, err)
	}
	if last := saved.DisplayChanges()[1]; last.Old != "Advanced off" || last.New != "Advanced on" {
		t.Fatalf("receipt %+v", last)
	}
}

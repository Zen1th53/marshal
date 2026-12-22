package tui

import (
	"strings"
	"testing"

	"github.com/Zen1th53/marshal/internal/settingscatalog"
)

// Only the chosen row says where its value comes from and why.
func TestSettingsListReasonsOnlyOnChosenRow(t *testing.T) {
	row := func(key, why string) settingscatalog.Row {
		return settingscatalog.Row{Key: key, Value: "2", Effective: "2", Scope: "project", Source: "project · " + why, Applies: "next run"}
	}
	cp := NewCommandPalette(NewTheme(ThemeNoColor, true, false), nil)
	cp.OpenList(settingsList, settingRows([]settingscatalog.Row{row("rework-limit", "why: first"), row("control", "why: second")}, nil))
	text := strings.Join(cp.Render(120, 36), "\n")
	for _, want := range []string{"rework-limit", "How often a task goes back", "control", "why: first"} {
		if !strings.Contains(text, want) {
			t.Fatal(want, text)
		}
	}
	if strings.Contains(text, "why: second") {
		t.Fatal(text)
	}
	cp.HandleKey(KeyEvent{Type: KeyDown})
	if text = strings.Join(cp.Render(120, 36), "\n"); strings.Contains(text, "why: first") || !strings.Contains(text, "why: second") {
		t.Fatal(text)
	}
}

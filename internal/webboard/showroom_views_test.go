package webboard

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/Zen1th53/marshal/internal/board/vm"
	"github.com/Zen1th53/marshal/internal/marshal"
	"github.com/Zen1th53/marshal/internal/settingscatalog"
)

// The showroom's scenes of the working views. A scene that names a view opens
// the page on it.
type showView struct {
	*showScene
	View string `json:"view"`
}

type viewStage struct {
	*showStage
	caps []SettingCapability
}

// newViewStage is a stage on which Advanced is on and every action is the
// stage's own.
func newViewStage(t *testing.T, b vm.Board, mode string) *viewStage {
	t.Helper()
	v := &viewStage{showStage: newShowStage(t, b, mode)}
	path := filepath.Join(t.TempDir(), "preferences.json")
	pref := settingscatalog.DefaultConsolePreference()
	pref.Advanced = true
	raw, err := json.Marshal(pref)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := settingscatalog.ApplyPreference(path, settingscatalog.ConsolePreferenceKey, string(raw), "owner", 0); err != nil {
		t.Fatal(err)
	}
	if err := v.server.ConfigureSettings(SettingsConfig{Store: settingsStoreAt(t, filepath.Join(t.TempDir(), "settings.db")), Source: func() SettingsState {
		s := SettingsState{ProjectID: "project", Fence: "session", Capabilities: append([]SettingCapability{}, v.caps...)}
		s.EnableConsole(path, 1)
		return s
	}}); err != nil {
		t.Fatal(err)
	}
	return v
}

func (v *viewStage) view(name, id, title string) *showView {
	v.begin("Views", id, title)
	return &showView{v.scene, name}
}

// showSettingCaps are the changes a page may make, as the terminal's Board
// offers them: a model and its effort are one choice.
func showSettingCaps() []SettingCapability {
	var out []SettingCapability
	set := func(key string, values ...string) {
		c := showCap("settings/set", "setting", key)
		c.Values = values
		out = append(out, c)
	}
	for _, d := range settingscatalog.Catalogue() {
		switch {
		case d.LockReason != "" || d.Key == settingscatalog.MarshalEffortKey || strings.HasSuffix(d.Key, "-worker-effort"):
		case d.Key == settingscatalog.MarshalModelKey:
			set(settingscatalog.MarshalChoiceKey)
		case settingscatalog.IsWorkerDefaultKey(d.Key):
			set(settingscatalog.WorkerChoiceKey(strings.TrimSuffix(d.Key, "-worker-model")))
		default:
			set(d.Key, d.Values...)
		}
	}
	set("setting-pin", "review-provider", "final-provider", "global-cap", "failover-order", "rework-limit",
		settingscatalog.MarshalChoiceKey, settingscatalog.WorkerChoiceKey("claude"))
	set(settingscatalog.ClaudeChatServicesKey, "on", "off")
	set(settingscatalog.ReadClaudeLimitsKey, "on", "off")
	return out
}

func showSettingRows(s marshal.Settings) []settingscatalog.Row {
	rows := append(settingscatalog.Rows(s, 1), settingscatalog.PolicyRows()...)
	return append(rows, settingscatalog.UserRows(settingscatalog.Preferences{}, func(string) string { return "" })...)
}

func editRow(rows []settingscatalog.Row, key string, do func(*settingscatalog.Row)) {
	for i := range rows {
		if rows[i].Key == key {
			do(&rows[i])
		}
	}
}

func showSettings(t *testing.T) []*showView {
	stage := func() (*viewStage, []settingscatalog.Row) {
		talk := showManual(t)
		v := newViewStage(t, talk.board, string(marshal.WorkModeManual))
		v.thread, v.caps = talk.thread, showSettingCaps()
		v.board.Workers = []vm.Worker{
			{Provider: "claude", Glyph: "✳", LeftPct: 58, SignedIn: true, Installed: true, Tag: "ready", TagTone: vm.ToneOK},
			{Provider: "codex", Glyph: "⬡", LeftPct: 71, SignedIn: true, Installed: true, Tag: "ready", TagTone: vm.ToneOK},
			{Provider: "agy", Glyph: "◆", LeftPct: -1, Installed: true, Tag: "not signed in", TagTone: vm.ToneWarn, Reason: "not signed in: run agy once"},
		}
		s := marshal.DefaultSettings()
		s.WorkMode, s.MarshalModel, s.MarshalEffort = marshal.WorkModeManual, "opus", "medium"
		rows := showSettingRows(s)
		pick := func(key, value, why string) {
			editRow(rows, key, func(r *settingscatalog.Row) { r.Pick, r.PickReason = value, why })
		}
		pick("review-provider", "codex", "Claude writes most tasks here, and another engine finds other mistakes.")
		pick("global-cap", "4", "This computer has stayed cool with four workers.")
		pick("rework-limit", "2", "No task here needed a third attempt.")
		return v, rows
	}
	show := func(v *viewStage, rows []settingscatalog.Row) {
		v.board.Settings = settingscatalog.Snapshot{Revision: 1, Rows: rows}
	}
	var out []*showView

	v, rows := stage()
	show(v, rows)
	out = append(out, v.view("settings", "settings", "Settings"))

	v, rows = stage()
	kept := v.caps[:0]
	for _, c := range v.caps {
		if c.Target.ID != "work-mode" && c.Target.ID != settingscatalog.MarshalChoiceKey {
			kept = append(kept, c)
		}
	}
	v.caps = kept
	editRow(rows, "work-mode", func(r *settingscatalog.Row) { r.LockedReason = marshal.ErrWorkModeLocked.Error() })
	editRow(rows, "marshal-model", func(r *settingscatalog.Row) {
		r.LockedReason = "the Marshal is answering; its model can be changed after the answer"
	})
	editRow(rows, "review-provider", func(r *settingscatalog.Row) {
		r.Value, r.Effective, r.Next = "claude", "claude", "claude"
		r.Source = "changed outside Marshal; set it again to confirm it"
	})
	editRow(rows, "global-cap", func(r *settingscatalog.Row) {
		r.Value, r.Effective, r.Next = "2", "2", "2"
		r.Source = "project · pinned: you set this value"
	})
	show(v, rows)
	out = append(out, v.view("settings", "settings-locked", "Settings: locked, pinned and changed outside"))

	v, rows = stage()
	v.caps = nil
	show(v, rows)
	out = append(out, v.view("settings", "settings-read", "Settings: only to read"))

	v, _ = stage()
	v.caps = nil
	show(v, nil)
	return append(out, v.view("settings", "settings-empty", "Settings: nothing reported yet"))
}

func showViews(t *testing.T) []*showView {
	return showSettings(t)
}

// TestShowroomViews writes the scenes of these views beside the others.
func TestShowroomViews(t *testing.T) {
	out := os.Getenv("MARSHAL_SHOWROOM_OUT")
	if out == "" {
		t.Skip("MARSHAL_SHOWROOM_OUT names the folder to write to")
	}
	for _, v := range showViews(t) {
		if len(v.Steps) == 0 || time.Since(v.Base) > time.Hour {
			t.Fatalf("%s holds no frame", v.ID)
		}
		data, err := json.Marshal(v)
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(out, "synthetic_"+v.ID+".json"), append(data, '\n'), 0o644); err != nil {
			t.Fatal(err)
		}
	}
}

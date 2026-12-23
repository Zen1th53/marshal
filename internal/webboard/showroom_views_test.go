package webboard

import (
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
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
	set("marshal-engine", "claude", "codex", "agy")
	set("setting-pin", "review-provider", "final-provider", "global-cap", "failover-order", "rework-limit",
		settingscatalog.MarshalChoiceKey, settingscatalog.WorkerChoiceKey("claude"))
	set(settingscatalog.ClaudeChatServicesKey, "on", "off")
	set(settingscatalog.ReadClaudeLimitsKey, "on", "off")
	for _, key := range settingscatalog.AdapterKeys() {
		set(key, settingscatalog.AdapterValues(key)...)
	}
	set("claude-adapter-version", "Update now", "Remove")
	set("codex-adapter-version", "Download")
	return out
}

func showSettingRows(s marshal.Settings) []settingscatalog.Row {
	rows := append(settingscatalog.Rows(s, 1), settingscatalog.PolicyRows()...)
	rows = append(rows, settingscatalog.UserRows(settingscatalog.Preferences{}, func(string) string { return "" })...)
	for _, a := range [][3]string{{"claude", "Claude Code", "0.119.2 on Node.js 24"}, {"codex", "Codex", "not installed"}} {
		at := slices.IndexFunc(rows, func(r settingscatalog.Row) bool { return r.Key == a[0]+"-adapter-updates" })
		rows = slices.Insert(rows, at+1, settingscatalog.Row{Key: a[0] + "-adapter-version", Value: a[2], Effective: a[2], Next: a[2], Scope: "user", Source: "Marshal's adapter folder",
			Applies: settingscatalog.AdapterApplies, OwnerOnly: true, Help: "Which version of the " + a[1] + " adapter Marshal has installed."})
	}
	return rows
}

func editRow(rows []settingscatalog.Row, key string, do func(*settingscatalog.Row)) {
	for i := range rows {
		if rows[i].Key == key {
			do(&rows[i])
		}
	}
}

// showEngines are the models and thinking levels to choose from, engine by
// engine, each shaped as the lists of the conversation's facts. The server
// sends them only for the engine of the conversation so far.
func showEngines() map[string]map[string]ConversationChoices {
	list := func(ids ...string) ConversationChoices {
		out := ConversationChoices{Options: []ConversationChoice{}}
		for _, id := range ids {
			out.Options = append(out.Options, ConversationChoice{ID: id, Name: id})
		}
		return out
	}
	claude := ConversationChoices{Options: []ConversationChoice{
		{ID: "opus", Name: "Opus 5.6", Meaning: "The most capable for everyday work."},
		{ID: "sonnet", Name: "Sonnet 5.6", Meaning: "Fast, for smaller tasks."},
		{ID: "haiku", Name: "Haiku 5.5", Meaning: "The fastest, for simple tasks."},
		{ID: "fable", Name: "Fable 5.2", Meaning: "For the hardest questions. Used only when you choose it."},
	}}
	return map[string]map[string]ConversationChoices{
		"claude":   {"model": claude, "level": list("low", "medium", "high", "xhigh", "max")},
		"codex":    {"model": list("gpt-6.3-astra", "gpt-6.2-sol", "gpt-6.2-mini"), "level": list("low", "medium", "high", "xhigh")},
		"agy":      {"model": list("gemini-4-neon", "gemini-4-argon", "gemini-3.8-flash"), "level": list("low", "medium", "high")},
		"opencode": {"model": list("opencode/kimi-k2", "opencode/deepseek-v4.1"), "level": list("low", "medium", "high")},
	}
}

// withEngines puts what the server does not send yet into a scene.
func withEngines(t *testing.T, v *showView) *showView {
	t.Helper()
	for _, step := range v.Steps {
		if step.Frame["settings"] == nil {
			continue
		}
		settings := map[string]json.RawMessage{}
		if err := json.Unmarshal(step.Frame["settings"], &settings); err != nil {
			t.Fatal(err)
		}
		engines, err := json.Marshal(showEngines())
		if err != nil {
			t.Fatal(err)
		}
		settings["engines"] = engines
		if step.Frame["settings"], err = json.Marshal(settings); err != nil {
			t.Fatal(err)
		}
	}
	return v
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
		rows := append(showSettingRows(s), settingscatalog.Row{Key: "marshal-engine", Value: "claude", Effective: "claude", Next: "claude",
			Scope: "project", Source: "project", Applies: "with the next conversation"})
		pick := func(key, value, why string) {
			editRow(rows, key, func(r *settingscatalog.Row) { r.Pick, r.PickReason = value, why })
		}
		pick("review-provider", "codex", "Claude writes most tasks here, and another engine finds other mistakes.")
		pick("global-cap", "4", "This computer has stayed cool with four workers.")
		pick("failover-order", "codex,claude,agy,opencode", "It has the most room this week.")
		pick("marshal-model", "opus", "It plans well and has room.")
		pick("marshal-effort", "medium", "")
		pick("rework-limit", "2", "No task here needed a third attempt.")
		return v, rows
	}
	show := func(v *viewStage, rows []settingscatalog.Row) {
		v.board.Settings = settingscatalog.Snapshot{Revision: 1, Rows: rows}
	}
	var out []*showView

	v, rows := stage()
	show(v, rows)
	v.board.Settings.Changes = []settingscatalog.Change{
		{ID: "c1", Revision: 1, Key: "failover-order", Old: "claude,codex,agy,opencode", New: "codex,claude,agy,opencode", Actor: "owner", At: v.began.Add(-26 * time.Hour)},
		{ID: "c2", Revision: 2, Key: "global-cap", Old: "4", New: "0", Actor: "marshal", At: v.began.Add(-3 * time.Hour)},
		{ID: "c3", Revision: 3, Key: "marshal-model", Old: "sonnet", New: "opus", Actor: "owner", At: v.began.Add(-2 * time.Hour)},
		{ID: "c4", Revision: 4, Key: "review-provider", Old: "codex", New: "any", Actor: "owner", At: v.began.Add(-40 * time.Minute)},
	}
	crash, counts := showCap("team/crash-reports.choose", "team", "crash-reports"), showCap("team/telemetry.choose", "team", "telemetry")
	crash.Values, counts.Values = settingscatalog.CrashReportsValues, []string{"keep", "off"}
	v.caps = append(v.caps, crash, counts)
	out = append(out, withEngines(t, v.view("settings", "settings", "Settings")))

	v, rows = stage()
	kept := v.caps[:0]
	for _, c := range v.caps {
		if c.Target.ID != "work-mode" && c.Target.ID != settingscatalog.MarshalChoiceKey && c.Target.ID != "marshal-engine" {
			kept = append(kept, c)
		}
	}
	v.caps = kept
	editRow(rows, "work-mode", func(r *settingscatalog.Row) { r.LockedReason = marshal.ErrWorkModeLocked.Error() })
	editRow(rows, "marshal-model", func(r *settingscatalog.Row) {
		r.LockedReason = "the Marshal is answering; its model can be changed after the answer"
	})
	editRow(rows, "marshal-engine", func(r *settingscatalog.Row) {
		r.LockedReason = "the Marshal is answering; its engine can be changed after the answer"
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
	out = append(out, withEngines(t, v.view("settings", "settings-locked", "Settings: locked, pinned and changed outside")))

	v, rows = stage()
	v.caps = nil
	show(v, rows)
	out = append(out, withEngines(t, v.view("settings", "settings-read", "Settings: only to read")))

	v, _ = stage()
	v.caps = nil
	show(v, nil)
	return append(out, v.view("settings", "settings-empty", "Settings: nothing reported yet"))
}

func showViews(t *testing.T) []*showView {
	return slices.Concat(showSettings(t), showTasks(t), showLimitViews(t), showHostViews(t), showLogViews(t))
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

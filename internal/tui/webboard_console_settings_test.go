package tui

import (
	"encoding/json"
	"os"
	"testing"

	"github.com/Zen1th53/marshal/internal/settingscatalog"
	"github.com/Zen1th53/marshal/internal/webboard"
)

func TestWebConsoleSettingOwnerAndFence(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("XDG_CONFIG_HOME", home)
	path, err := settingscatalog.PreferencesPath()
	if err != nil {
		t.Fatal(err)
	}
	st, _ := webSettingsTestStore(t)
	w := NewWorkspace(st, "project", "session")
	defer w.Close()
	pref := settingscatalog.DefaultConsolePreference()
	pref.Advanced = true
	value, err := json.Marshal(map[string]any{"revision": 0, "preference": pref})
	if err != nil {
		t.Fatal(err)
	}
	action := admitTestSetting(t, w, settingscatalog.ConsolePreferenceKey, string(value), 0)
	action.Command.TargetKind = "setting"
	denied := *action.Command
	denied.Owner = "visitor"
	if r := w.webSetting(webboard.Action{Kind: "cmd", Command: &denied, Commit: action.Commit}); r.Status != "refused" {
		t.Fatal(r)
	}
	stale := *action.Command
	stale.ProjectEpoch = webboard.SettingsEpoch("previous")
	if r := w.webSetting(webboard.Action{Kind: "cmd", Command: &stale, Commit: action.Commit}); r.Status != "refused" {
		t.Fatal(r)
	}
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Fatal("refusal touched preferences", err)
	}
	if r := w.webAct(action).res; r.Status != "done" {
		t.Fatal(r)
	}
	if r := w.webAct(action).res; r.Status != "refused" {
		t.Fatal("duplicate dispatch", r)
	}
	saved, err := settingscatalog.ReadPreferences(path)
	if err != nil || saved.Revision != 1 {
		t.Fatal(saved, err)
	}
	got, err := settingscatalog.ConsolePreferenceFor(saved)
	if err != nil || !got.Advanced {
		t.Fatal(got, err)
	}
}

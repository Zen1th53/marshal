package tui

import (
	"database/sql"
	"encoding/json"
	"fmt"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/Zen1th53/marshal/internal/board/vm"
	"github.com/Zen1th53/marshal/internal/settingscatalog"
	"github.com/Zen1th53/marshal/internal/store"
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

func TestWebConsoleSettingsHistoryProjection(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("XDG_CONFIG_HOME", home)
	path, err := settingscatalog.PreferencesPath()
	if err != nil {
		t.Fatal(err)
	}
	st, _ := webSettingsTestStore(t)
	pref := settingscatalog.DefaultConsolePreference()
	const edits = 4
	for revision := range edits {
		pref.Advanced = !pref.Advanced
		pref.Layout[0], pref.Layout[1] = pref.Layout[1], pref.Layout[0]
		value, err := json.Marshal(map[string]any{"revision": revision, "preference": pref})
		if err != nil {
			t.Fatal(err)
		}
		i := store.WebIntent{
			ProjectID: "project", Owner: "owner", Session: "session", RequestID: fmt.Sprintf("%032x", revision+1),
			Op: "settings/set", TargetKind: "setting", Key: settingscatalog.ConsolePreferenceKey, Value: string(value), Digest: string(value),
		}
		if _, err := st.AdmitWebSetting(t.Context(), i); err != nil {
			t.Fatal(err)
		}
		if res := webboard.ApplyConsoleEdit(st, path, i); res.Status != "done" {
			t.Fatal(res)
		}
	}
	snapshot, err := readSettingsView(t.Context(), st, "project", home)
	if err != nil {
		t.Fatal(err)
	}
	frame := webboard.FromBoard(vm.Board{Settings: snapshot})
	if len(frame.Settings.Changes) != edits {
		t.Fatal(frame.Settings.Changes)
	}
	for _, c := range frame.Settings.Changes {
		if c.Key != settingscatalog.ConsolePreferenceKey || c.Old == "" || c.New == "" || c.Old == c.New || strings.ContainsAny(c.Old+c.New, "{}") {
			t.Fatalf("expected compact Console history at revision %d", c.Revision)
		}
	}
	output := formatSettingsView(snapshot.Rows, snapshot.Changes)
	if !strings.Contains(output, settingscatalog.ConsolePreferenceKey) || strings.Contains(output, `"layout"`) {
		t.Fatal("unexpected terminal history")
	}
	saved, err := settingscatalog.ReadPreferences(path)
	if err != nil || len(saved.Changes) != edits {
		t.Fatal(saved, err)
	}
	for _, c := range saved.Changes {
		if !strings.Contains(c.Old, `"layout"`) || !strings.Contains(c.New, `"layout"`) {
			t.Fatal("lost durable layout audit")
		}
	}
}

func TestWebConsoleSettingKeepsTerminalResponsive(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("XDG_CONFIG_HOME", home)
	st, dbPath := webSettingsTestStore(t)
	w := NewWorkspace(st, "project", "session")
	defer w.Close()
	w.uiEvents = make(chan func(), 1)
	w.terminal = NewTerminal(strings.NewReader(""), &strings.Builder{})
	w.screen = NewScreen(w.terminal)
	w.homeBoard = true
	w.openSay()
	pref := settingscatalog.DefaultConsolePreference()
	pref.Advanced = true
	value, err := json.Marshal(map[string]any{"revision": 0, "preference": pref})
	if err != nil {
		t.Fatal(err)
	}
	action := admitTestSetting(t, w, settingscatalog.ConsolePreferenceKey, string(value), 0)
	action.Command.TargetKind = "setting"
	// Hold the SQLite writer until the input loop has handled another key.
	db, err := sql.Open("sqlite", dbPath)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	conn, err := db.Conn(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	if _, err := conn.ExecContext(t.Context(), "BEGIN IMMEDIATE"); err != nil {
		t.Fatal(err)
	}
	entered := make(chan struct{})
	action.Commit = func(effect func() webboard.Result) webboard.Result {
		close(entered)
		return effect()
	}
	ctx := t.Context()
	done := make(chan webboard.Result, 1)
	go func() { done <- w.webBoardAct(ctx, action) }()
	typed := make(chan string, 1)
	go func() {
		run := <-w.uiEvents
		run()
		<-entered
		w.handleTerminalKey(ctx, KeyEvent{Type: KeyRune, Rune: 'x'})
		typed <- w.composer.Text()
	}()
	select {
	case text := <-typed:
		if text != "x" {
			t.Errorf("composer = %q", text)
		}
	case <-time.After(2 * time.Second):
		t.Error("terminal input blocked by Console save")
	}
	select {
	case result := <-done:
		t.Fatalf("save returned while SQLite was locked: %+v", result)
	default:
	}
	if _, err := conn.ExecContext(ctx, "ROLLBACK"); err != nil {
		t.Fatal(err)
	}
	if result := <-done; result.Status != "done" {
		t.Fatal(result)
	}
}

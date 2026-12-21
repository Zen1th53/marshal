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

func TestWebConsoleConcurrentSettingKeepsTerminalResponsive(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("XDG_CONFIG_HOME", home)
	ctx := t.Context()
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
	console := admitTestSetting(t, w, settingscatalog.ConsolePreferenceKey, string(value), 0)
	console.Command.TargetKind = "setting"
	ordinary := *console.Command
	ordinary.RequestID = "11112233445566778899aabbccddeeff"
	ordinary.Key, ordinary.Value, ordinary.Digest = "rework-limit", "5", "ordinary"
	if _, err := st.AdmitWebSetting(ctx, ordinary); err != nil {
		t.Fatal(err)
	}

	db, err := sql.Open("sqlite", dbPath)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	conn, err := db.Conn(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	if _, err := conn.ExecContext(ctx, "BEGIN IMMEDIATE"); err != nil {
		t.Fatal(err)
	}

	// Use the server's admission mutex for both callbacks. The Console
	// claim cannot release it until the external SQLite writer yields.
	var server webboard.Server
	entered, waiting := make(chan struct{}), make(chan struct{})
	console.Commit = func(effect func() webboard.Result) webboard.Result {
		unlock := server.LockSettingsTarget()
		defer unlock()
		close(entered)
		return effect()
	}
	edit := webboard.Action{Kind: "cmd", Command: &ordinary, Commit: func(effect func() webboard.Result) webboard.Result {
		close(waiting)
		unlock := server.LockSettingsTarget()
		defer unlock()
		return effect()
	}}
	results := make(chan webboard.Result, 2)
	typed := make(chan string, 1)
	go func() {
		go func() { results <- w.webBoardAct(ctx, console) }()
		(<-w.uiEvents)()
		<-entered
		go func() { results <- w.webBoardAct(ctx, edit) }()
		(<-w.uiEvents)()
		<-waiting
		w.handleTerminalKey(ctx, KeyEvent{Type: KeyRune, Rune: 'x'})
		typed <- w.composer.Text()
	}()
	select {
	case text := <-typed:
		if text != "x" {
			t.Errorf("composer = %q", text)
		}
	case <-time.After(2 * time.Second):
		t.Error("terminal blocked behind an admitted settings command")
	}
	select {
	case result := <-results:
		t.Fatalf("command returned before writer release: %+v", result)
	default:
	}
	if _, err := conn.ExecContext(ctx, "ROLLBACK"); err != nil {
		t.Fatal(err)
	}
	for range 2 {
		select {
		case result := <-results:
			if result.Status != "done" {
				t.Error(result)
			}
		case <-time.After(2 * time.Second):
			t.Fatal("command did not finish after writer release")
		}
	}
}

func TestWebSettingDelayedModePublication(t *testing.T) {
	for _, scenario := range []string{"newer mode", "unrelated edit", "new attachment"} {
		t.Run(scenario, func(t *testing.T) {
			st, _ := webSettingsTestStore(t)
			w := NewWorkspace(st, "project", "session")
			defer w.Close()
			first := admitTestSetting(t, w, "work-mode", "manual", 0)
			var published chan struct{}
			// The server releases its target lock after the effect returns.
			// Run the next dispatch to completion in that exact gap, before
			// the first caller can process its successful commit.
			first.Commit = func(effect func() webboard.Result) webboard.Result {
				result := effect()
				if result.Status != "done" {
					t.Fatal(result)
				}
				if scenario == "new attachment" {
					w.mu.Lock()
					w.webAuthority++
					w.resetBoardSettingsLocked()
					w.mu.Unlock()
					return result
				}
				second := *first.Command
				second.RequestID = "10112233445566778899aabbccddeeff"
				second.Revision = 1
				second.Value = "auto"
				if scenario == "unrelated edit" {
					second.Key, second.Value = "rework-limit", "5"
				}
				second.Digest = second.Key + second.Value
				if _, err := st.AdmitWebSetting(t.Context(), second); err != nil {
					t.Fatal(err)
				}
				action := webboard.Action{Kind: "cmd", Command: &second, Commit: func(f func() webboard.Result) webboard.Result { return f() }}
				if r := w.webSetting(action); r.Status != "done" {
					t.Fatal(r)
				}
				w.chatBinding.mu.Lock()
				published = w.chatBinding.modeReady
				w.chatBinding.mu.Unlock()
				return result
			}
			if result := w.webSetting(first); result.Status != "done" {
				t.Fatal(result)
			}
			r, err := st.WebReceipt(t.Context(), "project", "owner", first.Command.RequestID, first.Command.Digest)
			if err != nil || r.Status != "applied" || r.Revision != 1 {
				t.Fatal(r, err)
			}
			w.mu.RLock()
			board := w.boardSettings
			w.mu.RUnlock()
			w.chatBinding.mu.Lock()
			ready := w.chatBinding.modeReady
			w.chatBinding.mu.Unlock()
			switch scenario {
			case "newer mode":
				if board.workMode != "auto" || w.manualModeSeen.Load() || published == nil || ready != published {
					t.Fatalf("stale mode or rebrief after Auto: %+v", board)
				}
			case "unrelated edit":
				if board.workMode != "manual" || !w.manualModeSeen.Load() || ready == nil || published != nil {
					t.Fatalf("lost Manual publication after unrelated change: %+v", board)
				}
			case "new attachment":
				if board.workMode != "" || w.manualModeSeen.Load() || ready != nil {
					t.Fatalf("old attachment published a mode or rebrief: %+v", board)
				}
			}
		})
	}
}

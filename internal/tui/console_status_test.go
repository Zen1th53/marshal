package tui

import (
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/Zen1th53/marshal/internal/board/vm"
	"github.com/Zen1th53/marshal/internal/settingscatalog"
	"github.com/rivo/uniseg"
)

func consoleStatusWorkspace(t *testing.T) *Workspace {
	t.Helper()
	dir := t.TempDir()
	t.Setenv("HOME", dir)
	t.Setenv("XDG_CONFIG_HOME", dir)
	w := quitTestWorkspace(t)
	t.Cleanup(w.Close)
	w.boardSettings.workMode = "manual"
	return w
}

func statusPress(t *testing.T, w *Workspace, keys ...string) {
	t.Helper()
	for _, key := range keys {
		if w.handleTerminalKey(t.Context(), ParseKey([]byte(key))) {
			t.Fatal("unexpected exit")
		}
	}
}

func TestConsoleStatusWebConflictAndRestart(t *testing.T) {
	w := consoleStatusWorkspace(t)
	c := newConsoleStatus("owner")
	idle := newConsoleStatus("owner")
	w.palette.consoleStatus, c.keys = c, true
	statusPress(t, w, "S")
	if !c.editor.Open {
		t.Fatal("editor did not open")
	}

	// Commit from a second client while the terminal is editing revision 0.
	st, _ := webSettingsTestStore(t)
	web := NewWorkspace(st, "project", "session")
	defer web.Close()
	pref := settingscatalog.DefaultConsolePreference()
	pref.Advanced, pref.HideDots = true, true
	pref.Layout[0], pref.Layout[6] = pref.Layout[6], pref.Layout[0]
	value, err := json.Marshal(map[string]any{"revision": 0, "preference": pref})
	if err != nil {
		t.Fatal(err)
	}
	action := admitTestSetting(t, web, settingscatalog.ConsolePreferenceKey, string(value), 0)
	action.Command.TargetKind = "setting"
	if result := web.webAct(action).res; result.Status != "done" {
		t.Fatal(result.Status)
	}
	w.palette.consoleStatus = idle
	frame := w.paintHome(boardVisual{theme: w.theme}, 80, 24)
	if !strings.Contains(frame[23], " adv ") || !idle.editor.Preference.HideDots || idle.revision != 1 {
		t.Fatal("idle home missed Web preferences")
	}
	w.palette.consoleStatus = c
	w.paintHome(boardVisual{theme: w.theme}, 80, 24)
	statusPress(t, w, " ")
	if c.revision != 1 || !slices.Equal(c.editor.Preference.Layout, pref.Layout) || c.editor.Selected != 6 || c.notice == "" {
		t.Fatal("stale edit was replayed or lost focus")
	}
	statusPress(t, w, "2", " ", "J", "\x1b[1;2B", "K", "\x1b[1;2A", "J", "\x1b")
	want := vm.StatusPresets()[1].Layout
	want[0].Enabled = false
	want[0], want[1] = want[1], want[0]
	if c.editor.Open || c.editor.Selected != 1 || c.revision != 8 {
		t.Fatalf("open=%t selection=%d revision=%d", c.editor.Open, c.editor.Selected, c.revision)
	}
	restarted := newConsoleStatus("owner")
	got := restarted.editor.Preference
	if restarted.revision != 8 || !got.Advanced || !got.HideDots || !slices.Equal(got.Layout, want) {
		t.Fatal("restart lost hidden order or shared display options")
	}

	statusPress(t, w, "S")
	for i, preset := range vm.StatusPresets() {
		statusPress(t, w, string(rune('1'+i)))
		if !slices.Equal(c.editor.Preference.Layout, preset.Layout) || c.editor.Selected != 0 {
			t.Fatal(preset.ID)
		}
	}
}

func TestConsoleStatusDeniedAndDamaged(t *testing.T) {
	w := consoleStatusWorkspace(t)
	c := newConsoleStatus("")
	w.palette.consoleStatus, c.keys = c, true
	statusPress(t, w, "S", "2")
	if _, err := os.Stat(c.path); !os.IsNotExist(err) || c.notice == "" || !slices.Equal(c.editor.Preference.Layout, settingscatalog.DefaultConsolePreference().Layout) {
		t.Fatal("unauthenticated edit changed preferences")
	}
	c = newConsoleStatus("visitor")
	w.palette.consoleStatus, c.keys = c, true
	statusPress(t, w, "S", "4", "\x1b", "S")
	if _, err := os.Stat(c.path); !os.IsNotExist(err) || c.notice == "" || !slices.Equal(c.editor.Preference.Layout, vm.StatusPresets()[3].Layout) {
		t.Fatal("visitor edit was persisted or not explained")
	}
	if err := os.MkdirAll(filepath.Dir(c.path), 0700); err != nil {
		t.Fatal(err)
	}
	const damaged = `{"revision":7,"values":{"console-display":"unsupported"}}`
	if err := os.WriteFile(c.path, []byte(damaged), 0600); err != nil {
		t.Fatal(err)
	}
	c = newConsoleStatus("owner")
	w.palette.consoleStatus, c.keys = c, true
	statusPress(t, w, "S", " ", "2")
	if raw, err := os.ReadFile(c.path); err != nil || string(raw) != damaged || c.readable || c.notice == "" {
		t.Fatal("damaged settings were replaced or editable")
	}
}

func TestConsoleStatusHomeAndFocus(t *testing.T) {
	w := consoleStatusWorkspace(t)
	v := boardVisual{theme: w.theme}
	if frame := w.paintHome(v, 80, 24); strings.Contains(frame[23], "TYPE") {
		t.Fatal("Console active without opt-in")
	}
	c := newConsoleStatus("owner")
	w.palette.consoleStatus = c
	c.draft = "keep draft"
	w.handleBoardKey(runeKey('S'))
	if c.editor.Open {
		t.Fatal("TYPE opened the status editor")
	}
	if frame := w.paintHome(v, 80, 24); !strings.Contains(frame[23], "TYPE") || !strings.Contains(frame[22], c.draft) {
		t.Fatal("missing focus or draft")
	}
	c.keys = true
	w.composer.SetText("draft")
	statusPress(t, w, "S")
	if c.editor.Open || w.composer.Text() != "draftS" {
		t.Fatal("editor intercepted composer input")
	}
	w.composer.SetText("")
	w.palette.Open()
	statusPress(t, w, "S")
	if c.editor.Open || !w.palette.IsOpen() {
		t.Fatal("editor intercepted palette input")
	}
	w.palette.Close()
	statusPress(t, w, "S")
	for _, size := range []struct {
		cols, rows int
		mode       ThemeMode
		unicode    bool
	}{
		{80, 24, ThemeDefault, true}, {48, 30, ThemeNoColor, false}, {120, 40, ThemeLight, true},
	} {
		v.theme = NewTheme(size.mode, size.unicode, false)
		frame := w.paintHome(v, size.cols, size.rows)
		if len(frame) != size.rows {
			t.Fatal("wrong height")
		}
		for i, row := range frame {
			if uniseg.StringWidth(StripANSI(row)) != size.cols {
				t.Fatalf("%d columns, bad row %d", size.cols, i)
			}
		}
		text := strings.Join(frame, "\n")
		if !strings.Contains(StripANSI(frame[size.rows-1]), "manual") {
			t.Fatal("home omitted current work mode")
		}
		if !strings.Contains(text, "Status line") || !strings.Contains(frame[size.rows-1], "KEYS") || !strings.Contains(frame[size.rows-2], c.draft) {
			t.Fatalf("missing editor, focus or draft at %d", size.cols)
		}
		if !size.unicode && strings.ContainsFunc(text, func(r rune) bool { return r > 127 || r == '\x1b' }) {
			t.Fatal("expected plain ASCII")
		}
	}
	statusPress(t, w, "\x1b")
	if c.editor.Open || !c.keys || c.revision != 0 {
		t.Fatal("resize or focus changed preferences")
	}
	w.palette.consoleStatus = nil
	if frame := w.paintHome(boardVisual{theme: w.theme}, 80, 24); strings.Contains(frame[23], "KEYS") || strings.Contains(frame[22], c.draft) {
		t.Fatal("legacy home changed")
	}
}

func TestConsoleStatusStopConfirmation(t *testing.T) {
	for name, key := range map[string]string{"Shift+X": "X", "Ctrl+X": "\x18"} {
		t.Run(name, func(t *testing.T) {
			w := consoleStatusWorkspace(t)
			c := newConsoleStatus("owner")
			w.palette.consoleStatus, c.keys = c, true
			statusPress(t, w, "S", key)
			if !c.editor.Open || !w.stopAsk.Load() || strings.ReplaceAll(quitOutput(w), "Shift+X", "Ctrl+X") != stopAskNote {
				t.Fatal("Stop did not reach the shared confirmation")
			}
		})
	}
}

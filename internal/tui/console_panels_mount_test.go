//go:build linux

package tui

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/Zen1th53/marshal/internal/app"
	"github.com/Zen1th53/marshal/internal/settingscatalog"
)

func mountPanelConsole(t *testing.T, w *Workspace, actor string) *consoleStatus {
	t.Helper()
	// The owner attaches as in production, without a named actor.
	ctx := t.Context()
	if actor != "owner" {
		ctx = context.WithValue(ctx, settingsActorKey{}, actor)
	}
	consoleViewCommand(t, w, ctx, "/view console")
	w.frameLinesFull(120, 40)
	c := w.consoleMount
	if c == nil || c.actor != actor || c.keys {
		t.Fatal("wrong Console attachment")
	}
	return c
}

func TestConsolePanelsMountKeys(t *testing.T) {
	w := consoleStatusWorkspace(t)
	c := mountPanelConsole(t, w, "owner")
	statusPress(t, w, "a", "l", "A", "L")
	w.handleTerminalKey(t.Context(), KeyEvent{Type: KeyLeft})
	statusPress(t, w, "\t", "A", "L")
	w.handleTerminalKey(t.Context(), KeyEvent{Type: KeyPaste, Paste: "aALl", Burst: true})
	w.handleTerminalKey(t.Context(), KeyEvent{Type: KeyRune, Rune: 'a', Burst: true})
	if _, rev := consolePanelsPref(t, c.path); rev != 0 || c.panels.Open() {
		t.Fatal("typing, paste or capitals activated Advanced")
	}
	statusPress(t, w, "l")
	if c.panelHint != "press a for advanced" {
		t.Fatal("wrong local hint", c.panelHint)
	}
	statusPress(t, w, "a", "L")
	if p, rev := consolePanelsPref(t, c.path); !p.Advanced || rev != 1 || c.panels.Open() {
		t.Fatal("lowercase toggle or uppercase Logs")
	}
	statusPress(t, w, "l")
	for _, size := range [][2]int{{120, 40}, {80, 24}, {48, 30}, {99, 24}, {100, 24}} {
		cols, rows := size[0], size[1]
		frame, _, _ := w.frameLinesFull(cols, rows)
		text := consolePanelsText(frame)
		if !c.panels.Open() || len(frame) != rows || !strings.Contains(text, "Logs") ||
			strings.Contains(text, "┌─ Logs") != (cols < 100) || !strings.Contains(frame[rows-1], "KEYS") {
			t.Fatalf("panel at %dx%d\n%s", cols, rows, text)
		}
		for _, line := range frame {
			if VisibleLen(line) != cols {
				t.Fatalf("width %d at %d: %q", VisibleLen(line), cols, line)
			}
		}
	}
	statusPress(t, w, "\x1b")
	if c.panels.Open() || !c.keys || c.focus.text != "alAL" || c.focus.cursor != 3 {
		t.Fatal("close lost focus or draft")
	}
	statusPress(t, w, "l", "S", "l", "a")
	if c.panels.Open() || !c.editor.Open || !c.editor.Preference.Advanced {
		t.Fatal("status editor lost priority")
	}
	statusPress(t, w, "\x1b", "l", "\t", "!")
	if c.panels.Open() || c.keys || w.composer.Text() != "alA!L" {
		t.Fatal("Tab lost the insertion point")
	}
}

func TestConsolePanelsMountReadOnly(t *testing.T) {
	for _, actor := range []string{"visitor", "", "worker"} {
		w := consoleStatusWorkspace(t)
		c := mountPanelConsole(t, w, actor)
		hw, _, _ := testWatcher(t, nil)
		w.hostWatch.Store(hw)
		statusPress(t, w, "\t", "a", "l", "h")
		if _, rev := consolePanelsPref(t, c.path); rev != 0 {
			t.Fatalf("%q created preferences", actor)
		}
		consolePanelsAdvancedOn(t, c.path)
		w.frameLinesFull(80, 24)
		statusPress(t, w, "l", "h", "a", "\x0b")
		if !w.palette.IsOpen() || c.panels != nil || w.palette.panelCount != 0 || w.palette.panelNotice == nil {
			t.Fatalf("%q gained panel input or lost unavailable notice", actor)
		}
		if pref, rev := consolePanelsPref(t, c.path); rev != 1 || !pref.Advanced {
			t.Fatalf("%q changed Advanced", actor)
		}
	}
}

func TestConsolePanelsMountPalette(t *testing.T) {
	w := consoleStatusWorkspace(t)
	c := mountPanelConsole(t, w, "owner")
	statusPress(t, w, "\t", "a", "\x0b", "l", "o", "g", "s")
	p := w.palette
	index := -1
	for i, action := range p.filtered {
		if action.panel != nil && action.Title == "Logs" {
			if action.Shortcut != "l" || action.panel.Key != "L" {
				t.Fatal("display copy replaced the original item")
			}
			index = i
		}
	}
	if index < 0 || c.panels.Open() || !strings.Contains(consolePanelsText(p.Render(80, 24)), "l  Logs") {
		t.Fatal("filtered Logs missing or activated during filtering")
	}
	p.Select(index)
	w.handleTerminalKey(t.Context(), KeyEvent{Type: KeyEnter, Burst: true})
	if !p.IsOpen() || c.panels.Open() {
		t.Fatal("burst ran palette action")
	}
	statusPress(t, w, "\r")
	if !c.panels.Open() || p.IsOpen() {
		t.Fatal("Enter did not choose painted Logs")
	}
	statusPress(t, w, "\x1b", "\x0b")
	for _, r := range "security" {
		statusPress(t, w, string(r))
	}
	legacy := false
	for _, a := range p.filtered {
		legacy = legacy || a.ID == "view.security"
		if a.panel != nil {
			t.Fatal("Security acquired an action")
		}
	}
	if !legacy || p.Selected() != -1 || p.panelNotice == nil || p.panelNotice.Focusable() || p.panelNotice.Key != "" {
		t.Fatal("Security notice displaced legacy access or acquired focus")
	}
	statusPress(t, w, "\r", " ", " ", "s", "o", "o", "n", "\x1b[B", "\r")
	lines := p.Render(80, 24)
	if !p.IsOpen() || p.Selected() != -1 || !strings.Contains(consolePanelsText(lines), "Security  soon (unavailable)") || len(p.Cells(80, 24)) != 0 || w.secView.Load() {
		t.Fatal("unavailable match had a target")
	}
	row, col := cellOf(t, w, 120, 40, "Security  soon (unavailable)", 0)
	if !click(w, row, col) || p.IsOpen() || w.secView.Load() || c.panels.Open() {
		t.Fatal("click on unavailable text ran a command")
	}
	statusPress(t, w, "?")
	frame, _, _ := w.frameLinesFull(120, 40)
	text := consolePanelsText(frame)
	if !strings.Contains(text, "Security  soon (unavailable)") || !strings.Contains(text, "a  Advanced") || !strings.Contains(text, "l  Logs") {
		t.Fatalf("Console help missing\n%s", text)
	}
	row, col = cellOf(t, w, 120, 40, "Security  soon (unavailable)", 0)
	if _, ok := w.boardHits.at(row-1, col-1); ok || !click(w, row, col) || w.secView.Load() {
		t.Fatal("Security help acquired a click target")
	}
}

func TestConsolePanelsMountDetach(t *testing.T) {
	w := consoleStatusWorkspace(t)
	c := mountPanelConsole(t, w, "owner")
	statusPress(t, w, "\t", "a", "l")
	p := c.panels
	if !p.Open() {
		t.Fatal("Logs not mounted")
	}
	pref, rev := consolePanelsPref(t, c.path)
	pref.Advanced = false
	if _, err := settingscatalog.ApplyConsolePreference(c.path, pref, "owner", rev); err != nil {
		t.Fatal(err)
	}
	w.frameLinesFull(120, 40)
	if p.Open() || !c.keys {
		t.Fatal("external change did not restore focus")
	}
	statusPress(t, w, "a", "l", "\x0b")
	var stale PaletteAction
	for _, a := range w.palette.filtered {
		if a.panel != nil && a.Shortcut == "a" {
			stale = a
		}
	}
	if stale.Run == nil || !p.Open() {
		t.Fatal("missing owner action or open panel")
	}
	next := mountPanelConsole(t, w, "visitor")
	statusPress(t, w, "\t")
	w.runPaletteAction(t.Context(), stale)
	if pref, rev := consolePanelsPref(t, next.path); rev != 3 || !pref.Advanced || p.Open() || w.palette.IsOpen() {
		t.Fatal("old attachment retained authority")
	}
	c = mountPanelConsole(t, w, "owner")
	statusPress(t, w, "\t", "l")
	p = c.panels
	consoleViewCommand(t, w, t.Context(), "/view board")
	if p.Open() || w.consoleMount != nil {
		t.Fatal("opt-out left panel open")
	}
	statusPress(t, w, "\x0b")
	if !w.palette.IsOpen() || w.palette.panelNotice != nil || w.palette.panelCount != 0 {
		t.Fatal("Console rows survived on the Board")
	}
}

func TestConsolePanelsMountPriority(t *testing.T) {
	w := consoleStatusWorkspace(t)
	c := mountPanelConsole(t, w, "owner")
	src := &fakeArchView{}
	w.archSource = src
	w.arch.mu.Lock()
	w.arch.snap = archSnapshot{Loaded: true, Status: app.ArchitectureStatus{Exists: true}}
	w.arch.mu.Unlock()
	statusPress(t, w, "\t", "o", "a", "O")
	if src.opens != 0 {
		t.Fatal("Simple or capital opened Web")
	}
	statusPress(t, w, "o")
	if src.opens != 1 || w.archView.Load() || c.panels.Open() {
		t.Fatal("architecture must use Web only")
	}
	hw, _, clock := testWatcher(t, nil)
	steps(hw, clock, 2)
	w.hostWatch.Store(hw)
	statusPress(t, w, "h")
	if !c.panels.Open() {
		t.Fatal("Host did not open")
	}
	statusPress(t, w, "\x03")
	w.v2m.mu.Lock()
	w.v2m.running, w.v2m.at, w.v2m.probe = true, time.Now(), v2Probe{TelemetryOn: true}
	w.v2m.mu.Unlock()
	if w.consolePanelInput(t.Context(), consolePanelsRune('t')) || c.panels.Open() {
		t.Fatal("t taken from usage question")
	}
	w.v2m.mu.Lock()
	w.v2m.probe.Told = true
	w.v2m.mu.Unlock()
	statusPress(t, w, "t")
	if !c.panels.Open() {
		t.Fatal("Tasks did not open")
	}
	statusPress(t, w, "\x1b")
	dvInbox(w, "one.example")
	w.frameLinesFull(80, 24)
	statusPress(t, w, "a", "l")
	if c.panels.Open() || !c.editor.Preference.Advanced {
		t.Fatal("panel displaced a decision")
	}
}

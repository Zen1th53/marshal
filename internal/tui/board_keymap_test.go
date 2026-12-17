//go:build linux

package tui

import (
	"strings"
	"testing"

	"github.com/Zen1th53/marshal/internal/tui/board/layout"
)

// boardKeyEvents is the events one keymap entry's Keys stands for; ok is
// false for a key the test cannot press (a description, not a key).
func boardKeyEvents(keys string) (out []KeyEvent, ok bool) {
	named := map[string]KeyType{"Esc": KeyEsc, "Enter": KeyEnter, "↑": KeyUp, "↓": KeyDown, "PgUp": KeyPgUp, "PgDn": KeyPgDn, "Ctrl+K": KeyCtrlK}
	for _, k := range strings.Fields(keys) {
		switch t, isNamed := named[k]; {
		case k == "space":
			out = append(out, KeyEvent{Type: KeyRune, Rune: ' '})
		case isNamed:
			out = append(out, KeyEvent{Type: t})
		case len([]rune(k)) == 1:
			out = append(out, KeyEvent{Type: KeyRune, Rune: []rune(k)[0]})
		default:
			return nil, false
		}
	}
	return out, true
}

// The help overlay and the palette list the keys the task names, from the
// one table.
func TestBoardKeymapListsEveryKey(t *testing.T) {
	listed := map[string]bool{}
	for _, k := range boardKeymap {
		for _, f := range strings.Fields(k.Keys) {
			listed[f] = true
		}
	}
	for _, want := range []string{"1", "s", "v", "a", "o", "q", "r", "i", "y", "w", "F11", "Esc", "Enter", "/", "space", "Ctrl+K", "Ctrl+X", "Ctrl+C", "PgUp", "PgDn", "a/A", "m/M"} {
		if !listed[want] {
			t.Errorf("the keymap lacks %q", want)
		}
	}
	for _, key := range []string{"2", "3", "4", "5", "6", "7", "8", "h", "b", "m", "?", "F1", "F7", "F10", "F12"} {
		if listed[key] {
			t.Errorf("the keymap still lists %q", key)
		}
	}
	// A help-only row (HelpOnly) is listed in the help, never the palette.
	actions := boardPaletteActions(nil)
	inPalette := 0
	for _, k := range boardKeymap {
		if !k.HelpOnly {
			inPalette++
		}
	}
	if len(actions) != inPalette {
		t.Fatalf("palette has %d key entries for %d keys", len(actions), inPalette)
	}
	shortcuts := map[string]string{}
	for _, a := range actions {
		shortcuts[a.ID] = a.Shortcut
	}
	for _, k := range boardKeymap {
		if keys, ok := shortcuts[k.ID]; !k.HelpOnly && (!ok || keys != k.Keys) {
			t.Errorf("palette lacks %s with shortcut %q", k.ID, k.Keys)
		}
	}
	for i, view := range []string{"the Board", "Host view", "Memory view", "Providers view", "Plan view", "Architecture view"} {
		if a := actions[i]; a.Title != "Open "+view || !a.View || a.Disabled {
			t.Errorf("palette entry %d: %+v, want Open %s", i, a, view)
		}
	}
	w, _ := boardWorkspace(t)
	defer w.Close()
	if got := w.palette.actions[0].Title; got != "Open the Board" {
		t.Fatalf("workspace palette starts with %q", got)
	}
	w.palette.Open()
	for _, r := range "architecture" {
		w.palette.HandleKey(KeyEvent{Type: KeyRune, Rune: r})
	}
	if len(w.palette.filtered) < 2 || w.palette.filtered[0].ID != "architecture.browse" || w.palette.filtered[1].Title != "Open Architecture view" {
		t.Fatalf("palette search for architecture: %+v", w.palette.filtered)
	}
	w.palette.Close()

	// Give each column room for the longest Manual description.
	th := NewTheme(ThemeNoColor, true, true)
	v := boardViewVisual(memEpoch, th)

	help, more, _ := v.helpOverlay(300, 1000, 0)
	if more != 0 {
		t.Fatalf("help with a tall body still scrolls %d lines", more)
	}
	plain := StripANSI(strings.Join(help, "\n"))
	for _, k := range boardKeymap {
		if v.helpHides(k) {
			continue
		}
		keys, label := k.Keys, k.What
		if keys == "" {
			keys, label = "Ctrl+K", k.action().Title
		}
		if !strings.Contains(plain, keys) || !strings.Contains(plain, label) {
			t.Errorf("help lacks %q %q", keys, label)
		}
	}
}

// Help hides Plan without a run and MCP inspection without a failure.
// Once there is a run, or MCP failed, they are listed again.
func TestBoardHelpHidesWhatCannotRun(t *testing.T) {
	th := NewTheme(ThemeNoColor, true, true)
	v := boardViewVisual(memEpoch, th)
	r := layout.Compute(120, 41, layout.Split).Overlay(0)
	paint := func(v boardVisual) string {
		help, _, _ := v.helpOverlay(r.W, 1000, 0)
		return StripANSI(strings.Join(help, "\n"))
	}
	hidden := []string{"Open Plan view", "Inspect MCP failure"}
	v.viewNoRun, v.mcpFailed = true, false
	got := paint(v)
	for _, s := range hidden {
		if strings.Contains(got, s) {
			t.Errorf("help with no run and MCP working lists %q", s)
		}
	}
	if !strings.Contains(got, "Open Memory view") || strings.Contains(got, "memory (MCP)") {
		t.Errorf("help's memory row is not plain:\n%s", got)
	}
	v.viewNoRun, v.mcpFailed = false, true
	got = paint(v)
	for _, s := range hidden {
		if !strings.Contains(got, s) {
			t.Errorf("help with a run and an MCP failure lacks %q", s)
		}
	}
}

func viewIndex(view string) int {
	for i, a := range boardPaletteActions(nil) {
		if a.Title == "Open "+view+" view" {
			return i
		}
	}
	return -1
}

// Open Help through the palette, scroll with j and dismiss without acting.
func TestBoardHelpOverlay(t *testing.T) {
	w, _, _ := viewsWorkspace(t)
	defer w.Close()
	ctx := t.Context()
	w.runBoardAction(ctx, "help")
	if !w.boardHelp.Load() {
		t.Fatal("Help action did not open the help")
	}
	th := NewTheme(ThemeNoColor, true, true)
	frame, _, _ := w.boardFrame(w.state, th, nil, 120, 40)
	plain := strings.Join(frame, "\n")
	for _, want := range []string{"KEYS", "VIEWS", "Open Architecture view", "F11", "Esc or ? closes"} {
		if !strings.Contains(plain, want) {
			t.Fatalf("help lacks %q:\n%s", want, plain)
		}
	}
	// At 80x24 it scrolls.
	frame, _, _ = w.boardFrame(w.state, th, nil, 80, 24)
	if !strings.Contains(strings.Join(frame, "\n"), "j/k scroll") || w.boardUI.helpMax == 0 {
		t.Fatalf("help at 80x24 does not scroll:\n%s", strings.Join(frame, "\n"))
	}
	if !w.handleBoardHelpKey(KeyEvent{Type: KeyRune, Rune: 'j'}) || w.boardUI.helpScroll != 1 || !w.boardHelp.Load() {
		t.Fatalf("j: scroll %d open %v", w.boardUI.helpScroll, w.boardHelp.Load())
	}
	if !w.handleBoardHelpKey(KeyEvent{Type: KeyRune, Rune: 'b'}) || w.boardHelp.Load() || w.archView.Load() {
		t.Fatal("b did not just close the help")
	}
	if w.handleBoardHelpKey(KeyEvent{Type: KeyRune, Rune: 'b'}) {
		t.Fatal("a closed help took a key")
	}
}

// Every registry row has a unique id, a Why wherever it gates itself, and
// is reachable by that id.
func TestBoardActionIDsUnique(t *testing.T) {
	if len(boardKeymap) != 54 {
		t.Fatalf("boardKeymap has %d rows, want 54", len(boardKeymap))
	}
	seen := map[string]bool{}
	for _, k := range boardKeymap {
		// Help-only reference lines (v0.9.4, the rebuild lines under
		// MANUAL) are text in the key list, not actions: they have no id.
		if k.HelpOnly && k.ID == "" {
			if k.Press != nil || k.Run != nil || k.Command != "" {
				t.Errorf("help-only row %q acts", k.Keys)
			}
			continue
		}
		if k.ID == "" {
			t.Errorf("%s %q has no ID", k.Group, k.Keys)
			continue
		}
		if seen[k.ID] {
			t.Errorf("duplicate ID %q", k.ID)
		}
		seen[k.ID] = true
		if k.When != nil && k.Why == nil {
			t.Errorf("%s has a When but no Why", k.ID)
		}
		if _, ok := boardAction(k.ID); !ok {
			t.Errorf("boardAction(%q) did not find the row", k.ID)
		}
	}
	if _, ok := boardAction("nope.nope"); ok {
		t.Error("boardAction found an unknown id")
	}
}

// runBoardAction runs a view's action exactly as its key does: the Board's
// key opens the view, the action opens the same view, and the Board's action
// returns to the Board.
func TestBoardActionRunsLikeItsKey(t *testing.T) {
	w, _, _ := viewsWorkspace(t)
	defer w.Close()
	hw, _, _ := testWatcher(t, nil)
	w.hostWatch.Store(hw)
	ctx := t.Context()
	open := map[string]func() bool{
		"Host": w.hostView.Load, "Memory": w.memView.Load, "Providers": w.provView.Load, "Verify": w.verView.Load,
		"Security": w.secView.Load, "Plan": w.planView.Load, "Architecture": w.archView.Load,
	}
	anyOpen := func() bool {
		for _, f := range open {
			if f() {
				return true
			}
		}
		return false
	}
	for _, k := range boardKeymap {
		if k.View == "" {
			continue
		}
		w.closeBodyViews()
		if k.View == "Board" {
			w.openArchView()
			w.runBoardAction(ctx, k.ID)
			if anyOpen() {
				t.Errorf("%s did not return to the Board", k.ID)
			}
			continue
		}
		w.runBoardAction(ctx, k.ID)
		if !open[k.View]() {
			t.Errorf("%s did not open the %s view", k.ID, k.View)
		}
		for other, f := range open {
			if other != k.View && f() {
				t.Errorf("%s left the %s view open", k.ID, other)
			}
		}
	}
}

// An action that cannot run now runs nothing and says why: with no host
// vitals, view.host leaves the Host view shut and answers with its Why.
func TestBoardActionUnavailableSaysWhy(t *testing.T) {
	w, _ := boardWorkspace(t)
	defer w.Close()
	ctx := t.Context()
	if w.hostWatch.Load() != nil {
		t.Fatal("the fixture already has host vitals")
	}
	k, ok := boardAction("view.host")
	if !ok {
		t.Fatal("view.host is not in the registry")
	}
	w.runBoardAction(ctx, "view.host")
	if w.hostView.Load() {
		t.Error("view.host opened the Host view with no vitals")
	}
	want := k.Why(w)
	w.mu.RLock()
	got := w.state.LastOutput
	w.mu.RUnlock()
	if got != want {
		t.Errorf("answer %q, want the row's Why %q", got, want)
	}
}

func TestBoardHelpGoldens(t *testing.T) {
	t.Setenv("COLORTERM", "")
	t.Setenv("BOARD_TRUECOLOR", "")
	th := NewTheme(ThemeDefault, true, true)
	for _, tc := range []struct {
		name string
		w, h int
	}{{"split-120x40", 120, 40}, {"split-80x24", 80, 24}} {
		t.Run(tc.name, func(t *testing.T) {
			v := boardViewVisual(memEpoch, th)
			l := layout.Compute(tc.w, tc.h, layout.Split)
			r := l.Overlay(0)
			v.hints = goldenHints(v)
			v.telemetry = "anonymous telemetry: off"
			help, _, _ := v.helpOverlay(r.W, r.H, 0)
			frame := overlayBoard(paintBoard(l, th, v.render), l, th, 0, help)
			checkViewGolden(t, helpGoldenName, tc.name, frame, tc.w)
		})
	}
}

func mustAction(t *testing.T, id string) boardKey {
	t.Helper()
	k, ok := boardAction(id)
	if !ok {
		t.Fatalf("%s is not in the registry", id)
	}
	return k
}

func TestDuplicateViewKeysStayHidden(t *testing.T) {
	w, _, _ := viewsWorkspace(t)
	defer w.Close()
	hw, _, _ := testWatcher(t, nil)
	w.hostWatch.Store(hw)

	// Since 0.9.4 ("One screen, few keys") the views open from Ctrl+K; a
	// bare view key on Home is stray.
	for _, view := range []struct {
		name   string
		action string
		open   func() bool
	}{
		{"Home", "", func() bool { return !w.anyBodyView() }},
		{"Host", "view.host", w.hostView.Load},
		{"Memory", "view.memory", w.memView.Load},
		{"Providers", "view.providers", w.provView.Load},
		{"Plan", "view.plan", w.planView.Load},
		{"Architecture status", "view.architecture", w.archView.Load},
	} {
		t.Run(view.name, func(t *testing.T) {
			w.closeBodyViews()
			if view.action != "" {
				if w.runBoardAction(t.Context(), view.action); !view.open() {
					t.Fatalf("%s did not open %s: %q", view.action, view.name, dvOutput(w))
				}
			}
			for _, key := range []rune{'5', '6'} {
				w.handleTerminalKey(t.Context(), KeyEvent{Type: KeyRune, Rune: key})
				if w.verView.Load() || w.secView.Load() || !view.open() {
					t.Fatalf("%c switched away from %s", key, view.name)
				}
			}
		})
	}
}

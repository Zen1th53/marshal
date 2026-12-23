//go:build linux

package tui

import (
	"bytes"
	"os"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/Zen1th53/marshal/internal/settingscatalog"
)

// saveOpeningPreference stores a status line of the owner's own before the
// window opens, and returns it with the file as it was written.
func saveOpeningPreference(t *testing.T) (pref settingscatalog.ConsolePreference, path string, file []byte) {
	t.Helper()
	path, err := settingscatalog.PreferencesPath()
	if err != nil {
		t.Fatal(err)
	}
	pref = settingscatalog.DefaultConsolePreference()
	pref.Advanced, pref.HideDots = true, true
	pref.Layout[0], pref.Layout[1] = pref.Layout[1], pref.Layout[0]
	if _, err := settingscatalog.ApplyConsolePreference(path, pref, "owner", 0); err != nil {
		t.Fatal(err)
	}
	if file, err = os.ReadFile(path); err != nil {
		t.Fatal(err)
	}
	return pref, path, file
}

// TestOpeningConsoleKeepsSavedPreferences: whatever the window opens on, its
// first Home is the Console, ready for typing, with the owner's saved status
// line; opening writes nothing to the preferences.
func TestOpeningConsoleKeepsSavedPreferences(t *testing.T) {
	for _, tc := range []struct {
		name       string
		cols, rows int
		plays      bool // the opening animation comes first
		activeRun  bool
		reduced    bool
		open       func(t *testing.T) *Workspace
		shows      string
	}{
		{name: "first launch", cols: 80, rows: 24, plays: true, open: consoleStatusWorkspace},
		{name: "onboarding", cols: 80, rows: 24, plays: true, shows: "$ " + consoleFirstUseCodex, open: func(t *testing.T) *Workspace {
			w, _ := firstUseShell(t)
			return w
		}},
		{name: "resume", cols: 120, rows: 40, activeRun: true, shows: "registry.npmjs.org:443", open: func(t *testing.T) *Workspace {
			dir := t.TempDir()
			t.Setenv("HOME", dir)
			t.Setenv("XDG_CONFIG_HOME", dir)
			w, _ := boardWorkspace(t)
			t.Cleanup(w.Close)
			w.homeBoard = true
			w.terminal = NewTerminal(strings.NewReader(""), &strings.Builder{})
			w.screen = NewScreen(w.terminal)
			return w
		}},
		{name: "reduced motion", cols: 80, rows: 24, reduced: true, open: consoleStatusWorkspace},
		{name: "small terminal", cols: 60, rows: 16, open: consoleStatusWorkspace},
	} {
		t.Run(tc.name, func(t *testing.T) {
			w := tc.open(t)
			pref, path, file := saveOpeningPreference(t)
			t.Setenv("TERM", "xterm-256color")
			t.Setenv("MARSHAL_REDUCED_MOTION", "")
			if tc.reduced {
				t.Setenv("MARSHAL_REDUCED_MOTION", "1")
			}
			w.theme = NewTheme(ThemeNoColor, true, true)
			defer stubOpeningRun(tc.activeRun)()
			ticker := &openingFakeTicker{c: make(chan time.Time)}
			defer setOpeningTicker(ticker)()
			size := openingTermSize
			openingTermSize = func(*Workspace) (int, int) { return tc.cols, tc.rows }
			defer func() { openingTermSize = size }()

			w.startOpening(t.Context())
			defer w.detachConsole()
			if w.openingAnimating() != tc.plays {
				t.Fatalf("opening animation playing = %t, want %t", !tc.plays, tc.plays)
			}
			if tc.plays {
				if text := plainFrame(w, tc.cols, tc.rows); strings.Contains(text, "TYPE") {
					t.Fatalf("Console painted under the opening:\n%s", text)
				}
				// The text that ends the opening is typed into the line.
				statusPress(t, w, "q", "x")
				if w.openingAnimating() || w.composer.Text() != "qx" {
					t.Fatalf("typing left animating=%t, draft %q", w.openingAnimating(), w.composer.Text())
				}
				statusPress(t, w, "\x7f", "\x7f", "\x1b")
				ticker.c <- time.Time{} // the opening's loop sees its end
				w.launch.mu.Lock()
				w.launch.phase = launchReady // the check of the project is over too
				w.launch.mu.Unlock()
			}
			plainFrame(w, tc.cols, tc.rows)
			w.workers.wg.Wait()
			text := plainFrame(w, tc.cols, tc.rows)

			c := w.consoleMount
			if c == nil || c.keys || c.actor != "owner" || c.thread == nil || c.firstUse == nil || !strings.Contains(text, "TYPE") {
				t.Fatalf("Console is not open ready for typing:\n%s", text)
			}
			if !strings.Contains(text, tc.shows) {
				t.Fatalf("the screen lacks %q:\n%s", tc.shows, text)
			}
			got := c.editor.Preference
			if !c.readable || c.revision != 1 || !got.Advanced || !got.HideDots || !slices.Equal(got.Layout, pref.Layout) {
				t.Fatalf("saved status line not used: revision %d, notice %q, %+v", c.revision, c.notice, got)
			}
			if now, err := os.ReadFile(path); err != nil || !bytes.Equal(now, file) {
				t.Fatalf("opening changed the preferences (%v)", err)
			}
			statusPress(t, w, "h", "i")
			if w.composer.Text() != "hi" {
				t.Fatalf("typed text went to %q", w.composer.Text())
			}
		})
	}
}

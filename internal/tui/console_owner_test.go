//go:build linux

package tui

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/Zen1th53/marshal/internal/app"
	"github.com/Zen1th53/marshal/internal/board/vm"
	"github.com/Zen1th53/marshal/internal/settingscatalog"
	"github.com/Zen1th53/marshal/internal/webboard"
)

// typeConsoleView types a view command at the prompt of a running terminal
// loop. Whatever ctx says about the actor must survive the command worker.
func typeConsoleView(t *testing.T, w *Workspace, ctx context.Context, line string) {
	t.Helper()
	if w.uiEvents == nil {
		w.uiEvents = make(chan func(), 64)
	}
	w.mu.Lock()
	w.state.LastCommand = ""
	w.mu.Unlock()
	for _, r := range line + "\r" {
		if w.handleTerminalKey(ctx, ParseKey([]byte(string(r)))) {
			t.Fatal("unexpected exit")
		}
	}
	pumpUntil(t, w, line, func() bool { return w.GetUIState().LastCommand == line })
	w.frameLinesFull(120, 40)
}

func consoleOwnerFrame(w *Workspace) []string {
	lines, _, _ := w.frameLinesFull(120, 40)
	for i := range lines {
		lines[i] = StripANSI(lines[i])
	}
	return lines
}

func TestConsoleOwnerTypedAttachment(t *testing.T) {
	w := consoleStatusWorkspace(t)
	src := &fakeArchView{}
	w.archSource = src
	w.arch.mu.Lock()
	w.arch.snap = archSnapshot{Loaded: true, Status: app.ArchitectureStatus{Exists: true}}
	w.arch.mu.Unlock()
	hw, _, clock := testWatcher(t, nil)
	steps(hw, clock, 2)
	w.hostWatch.Store(hw)

	typeConsoleView(t, w, t.Context(), "/view console")
	c := w.consoleMount
	if c == nil || c.actor != "owner" || c.panels == nil {
		t.Fatal("the local terminal did not attach as the owner")
	}
	statusPress(t, w, "\t", "a")
	if p, rev := consolePanelsPref(t, c.path); !p.Advanced || rev != 1 {
		t.Fatal("a did not save Advanced")
	}
	if lines := consoleOwnerFrame(w); !strings.Contains(lines[39], " adv ") {
		t.Fatalf("Advanced missing on the next frame: %q", lines[39])
	}
	for _, panel := range []struct{ key, title string }{{"l", "Logs"}, {"t", "Tasks"}, {"h", "Host"}} {
		statusPress(t, w, panel.key)
		if text := strings.Join(consoleOwnerFrame(w), "\n"); !c.panels.Open() || !strings.Contains(text, panel.title) {
			t.Fatalf("%s did not open %s\n%s", panel.key, panel.title, text)
		}
		statusPress(t, w, "\x1b")
		if c.panels.Open() || !c.keys {
			t.Fatalf("Esc did not close %s", panel.title)
		}
	}
	statusPress(t, w, "o")
	if src.opens != 1 {
		t.Fatal("o did not open the architecture on the Web")
	}

	statusPress(t, w, "\x0b")
	var rows []string
	for _, action := range w.palette.filtered {
		if action.panel != nil {
			rows = append(rows, strings.TrimSpace(action.Shortcut+" "+action.Title))
		}
	}
	for _, want := range []string{"a Advanced on or off", "Chat", "o Architecture in the Web", "l Logs", "t Tasks and lanes", "Limits", "h Host", "Settings"} {
		if !slices.Contains(rows, want) {
			t.Errorf("Ctrl+K lacks %q: %q", want, rows)
		}
	}
	statusPress(t, w, "\x1b", "?")
	help := strings.Join(consoleOwnerFrame(w), "\n")
	for _, want := range []string{"a  Advanced on or off", "l  Logs", "t  Tasks and lanes", "h  Host", "o  Architecture in the Web"} {
		if !strings.Contains(help, want) {
			t.Errorf("help lacks %q\n%s", want, help)
		}
	}
}

// An actor named by the caller, even an empty one, never becomes the owner
// on its way through the prompt and the command worker.
func TestConsoleOwnerTypedReadOnly(t *testing.T) {
	const visitorNote = "Status changes apply only to this session."
	const refusedNote = "Status not saved. Review the current settings."
	for actor, notice := range map[string]string{"visitor": visitorNote, "": refusedNote, "worker": refusedNote} {
		w := consoleStatusWorkspace(t)
		ctx := context.WithValue(t.Context(), settingsActorKey{}, actor)
		typeConsoleView(t, w, ctx, "/view console")
		typeConsoleView(t, w, ctx, "/view board")
		if w.consoleMount != nil {
			t.Fatalf("%q did not leave the Console", actor)
		}
		typeConsoleView(t, w, ctx, "/view console")
		c := w.consoleMount
		if c == nil || c.actor != actor || c.panels != nil {
			t.Fatalf("%q gained owner access", actor)
		}
		statusPress(t, w, "\t", "a", "l", "t", "h", "o", "S", "2")
		if text := strings.Join(consoleOwnerFrame(w), "\n"); !strings.Contains(text, notice) {
			t.Fatalf("%q was not told %q\n%s", actor, notice, text)
		}
		if _, err := os.Stat(c.path); !os.IsNotExist(err) {
			t.Fatalf("%q changed the saved settings", actor)
		}
	}

	// A request nobody typed does not inherit the owner's authority.
	w := consoleStatusWorkspace(t)
	consoleViewCommand(t, w, withAutomaticProposalContext(t.Context()), "/view console")
	if c := w.palette.consoleStatus; c == nil || c.actor != "" || c.panels != nil {
		t.Fatal("an automatic request attached as the owner")
	}
}

func TestConsoleOwnerStatusReachesWeb(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("XDG_CONFIG_HOME", home)
	t.Setenv("TMUX", "")
	t.Setenv("MARSHAL_TEST_FORCE_TMUX", "")
	st, _ := webSettingsTestStore(t)
	w := NewWorkspace(st, "project", "session")
	t.Cleanup(w.Close)
	w.homeBoard = true
	w.boardSettings.workMode = "manual"
	w.theme = NewTheme(ThemeNoColor, true, false)
	w.terminal = NewTerminal(strings.NewReader(""), &strings.Builder{})
	w.screen = NewScreen(w.terminal)
	read := consoleOwnerWeb(t, w)
	if got := read(); got == nil || got.Revision != 0 {
		t.Fatalf("Web settings before the edit: %+v", got)
	}

	typeConsoleView(t, w, t.Context(), "/view console")
	statusPress(t, w, "\t", "S")
	before := consoleOwnerFrame(w)[39]
	statusPress(t, w, " ")
	after := consoleOwnerFrame(w)[39]
	// Without its own segment the mode is the compact switch in front.
	if strings.Contains(before, "⇄") || !strings.Contains(after, "manual ⇄") {
		t.Fatalf("the next frame missed the edit: %q, then %q", before, after)
	}
	statusPress(t, w, "2")
	c := w.consoleMount
	want := vm.StatusPresets()[1].Layout
	saved, err := settingscatalog.ReadPreferences(c.path)
	if err != nil || saved.Revision != 2 || saved.Changes[1].Actor != "owner" || c.notice != "" {
		t.Fatalf("status line not saved as the owner: %+v %v %q", saved, err, c.notice)
	}
	// The Web may reuse its last settings read for a few seconds.
	var got *webboard.ConsoleSettings
	for deadline := time.Now().Add(15 * time.Second); time.Now().Before(deadline); time.Sleep(100 * time.Millisecond) {
		if got = read(); got != nil && got.Revision == 2 {
			break
		}
	}
	if got == nil || got.Revision != 2 || !slices.Equal(got.Preference.Layout, want) {
		t.Fatalf("the Web did not get the terminal's status line: %+v", got)
	}
}

// consoleOwnerWeb reads the Console settings as the owner's page does, from
// the workspace's own Web Board.
func consoleOwnerWeb(t *testing.T, w *Workspace) func() *webboard.ConsoleSettings {
	t.Helper()
	srv, err := w.webBoardServer()
	if err != nil {
		t.Fatal(err)
	}
	link, err := srv.Link()
	if err != nil {
		t.Fatal(err)
	}
	u, err := url.Parse(link)
	if err != nil {
		t.Fatal("invalid board link")
	}
	request := func(method, path, bearer string, out any) {
		t.Helper()
		req := httptest.NewRequestWithContext(t.Context(), method, "http://"+u.Host+path, bytes.NewReader(nil))
		req.Header.Set("Authorization", "Bearer "+bearer)
		req.Header.Set("Origin", "http://"+u.Host)
		req.Header.Set("Sec-Fetch-Site", "same-origin")
		resp := httptest.NewRecorder()
		srv.Handler().ServeHTTP(resp, req)
		if resp.Code != http.StatusOK {
			t.Fatalf("%s: HTTP %d", path, resp.Code)
		}
		if err := json.NewDecoder(resp.Body).Decode(out); err != nil {
			t.Fatal(err)
		}
	}
	var auth struct{ Session string }
	request(http.MethodPost, "/api/session", u.Query().Get("t"), &auth)
	return func() *webboard.ConsoleSettings {
		var frame webboard.Frame
		request(http.MethodGet, "/api/board", auth.Session, &frame)
		if frame.SettingsActions == nil {
			return nil
		}
		return frame.SettingsActions.Console
	}
}

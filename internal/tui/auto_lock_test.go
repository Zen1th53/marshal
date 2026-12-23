//go:build linux

package tui

import (
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/Zen1th53/marshal/internal/marshal"
	"github.com/Zen1th53/marshal/internal/webboard"
)

func lockAuto(t *testing.T) { t.Cleanup(marshal.SetAutoOpenForTests(false)) }

func lockedConsole(t *testing.T) *Workspace {
	t.Helper()
	lockAuto(t)
	_, w := settingsWorkspace(t)
	w.terminal = NewTerminal(strings.NewReader(""), &strings.Builder{})
	w.screen = NewScreen(w.terminal)
	w.theme = NewTheme(ThemeNoColor, true, false)
	w.homeBoard = true
	w.endOpening()
	w.refreshBoardSettings(t.Context())
	return w
}

func requireAutoRefused(t *testing.T, w *Workspace, revision int64) {
	t.Helper()
	if out := w.GetUIState().LastOutput; out != marshal.AutoLockedText {
		t.Fatalf("Auto was answered with %q", out)
	}
	record, err := w.runtime.Store().GetMarshalSettings(t.Context(), w.projectID)
	if err != nil || record.Revision != revision || record.Value.WorkMode != marshal.WorkModeManual {
		t.Fatalf("choosing Auto left %q at revision %d, error %v", record.Value.WorkMode, record.Revision, err)
	}
}

func TestAutoLockedInTheConsole(t *testing.T) {
	w := lockedConsole(t)
	typeConsoleView(t, w, t.Context(), "/view console")
	statusPress(t, w, "\t")
	text := requirePaintedConsole(t, w, "KEYS")
	for _, want := range []string{"[m/M] Manual", "⊘ Auto · Soon"} {
		if !strings.Contains(text, want) {
			t.Fatalf("the first question lacks %q:\n%s", want, text)
		}
	}
	if strings.Contains(text, "[a/A]") {
		t.Fatalf("the first question offers Auto:\n%s", text)
	}
	statusPress(t, w, "a")
	requireAutoRefused(t, w, 0)
	if text := requirePaintedConsole(t, w, "KEYS"); !strings.Contains(strings.Join(strings.Fields(text), " "), "Auto is locked in this version") {
		t.Fatalf("the answer is not on the screen:\n%s", text)
	}
	statusPress(t, w, "m")
	w.refreshBoardSettings(t.Context())
	record, err := w.runtime.Store().GetMarshalSettings(t.Context(), w.projectID)
	if err != nil || record.Revision != 1 || record.Value.WorkMode != marshal.WorkModeManual {
		t.Fatalf("m stored %q at revision %d, error %v", record.Value.WorkMode, record.Revision, err)
	}

	c := w.mountedConsole()
	found := false
	for _, a := range w.consoleFunctions(c, nil) {
		if a.ID != "console.mode" {
			continue
		}
		found = true
		if a.Title != "⊘ Auto · Soon" {
			t.Fatalf("Functions show %q", a.Title)
		}
		w.setOutput("", false)
		a.Run(w, t.Context())
		requireAutoRefused(t, w, 1)
	}
	if !found {
		t.Fatal("Functions no longer show Auto")
	}
	keys := ""
	for _, row := range w.consoleKeyRows(c, w.boardV2()) {
		keys += row.Text + " " + row.Hint + "\n"
	}
	if !strings.Contains(keys, "mode: manual · ⊘ Auto · Soon") || strings.Contains(keys, "auto or manual") {
		t.Fatalf("the keys say:\n%s", keys)
	}
	w.setOutput("", false)
	w.consoleSwitchMode(t.Context())
	requireAutoRefused(t, w, 1)
}

func TestAutoLockedOnTheClassicBoard(t *testing.T) {
	w := lockedConsole(t)
	text := boardPlainText(w)
	if !strings.Contains(text, "[m/M] Manual") || !strings.Contains(text, "⊘ Auto · Soon") || strings.Contains(text, "[a/A]") {
		t.Fatalf("the first question:\n%s", text)
	}
	if !w.handleWorkModeKey(KeyEvent{Type: KeyRune, Rune: 'A'}) {
		t.Fatal("A was not answered")
	}
	requireAutoRefused(t, w, 0)
	if ask := chooseModeFirst("Choose a work mode first"); strings.Contains(ask, "a/A") {
		t.Fatalf("a key that needs the mode says %q", ask)
	}
	if got := asciiReplacer.Replace(lockSign); got != "x" {
		t.Fatalf("the ASCII theme draws %q", got)
	}
}

func boardPlainText(w *Workspace) string {
	lines, _, _ := w.frameLinesFull(120, 40)
	return StripANSI(strings.Join(lines, "\n"))
}

func TestTypedAutoIsRefusedWhileLocked(t *testing.T) {
	w := lockedConsole(t)
	for revision := range int64(2) {
		out, err := NewCommandHandler(w).Handle(t.Context(), "/marshal settings work-mode auto")
		if err != nil || out != marshal.AutoLockedText {
			t.Fatalf("the typed command was answered with %q, %v", out, err)
		}
		record, err := w.runtime.Store().GetMarshalSettings(t.Context(), w.projectID)
		if err != nil || record.Revision != revision {
			t.Fatalf("revision %d, %v", record.Revision, err)
		}
		if revision == 0 {
			if out, err := NewCommandHandler(w).Handle(t.Context(), "/marshal settings work-mode manual"); err != nil {
				t.Fatalf("Manual: %q, %v", out, err)
			}
		}
	}
	view, err := w.marshalSettings(t.Context(), nil)
	if err != nil || !strings.Contains(view, "Auto is locked in this version") {
		t.Fatalf("the settings do not say that Auto is locked: %v\n%s", err, view)
	}
}

func TestAutoLockedOnTheWebBoard(t *testing.T) {
	w, _ := receiptTestWorkspace(t, "web-auto-lock")
	lockAuto(t)
	page := openWebPage(t, w)
	if top := page.frame().Top; top.AutoLocked != marshal.AutoLockedText {
		t.Fatalf("the page is told %q", top.AutoLocked)
	}
	if offer, ok := page.offered("settings/set", "work-mode"); ok {
		for _, value := range offer.Values {
			if value == "auto" {
				t.Fatal("the page may choose Auto")
			}
		}
		if code, answer := page.press(offer, webboard.SettingPayload{Key: "work-mode", Value: "auto"}); code == http.StatusOK && answer.Status != "refused" {
			t.Fatalf("Auto from a page: %d %+v", code, answer)
		}
	}
	settings := marshal.DefaultSettings()
	settings.WorkMode = marshal.WorkModeManual
	record, err := w.runtime.Store().GetMarshalSettings(t.Context(), w.projectID)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := w.runtime.Store().SetMarshalSettings(t.Context(), w.projectID, settings, record.Revision); err != nil {
		t.Fatal(err)
	}
	waitUntil(t, "the work mode to leave the page's choices", func() bool {
		_, ok := page.offered("settings/set", "work-mode")
		return !ok
	})
}

func TestAutoLockNoticeIsShownOnce(t *testing.T) {
	w := lockedConsole(t)
	st := w.runtime.Store()
	const note = "this project is now in Manual"
	if err := st.RecordAutoLockNotice(t.Context(), w.runtime.ProjectID(), note, time.Now()); err != nil {
		t.Fatal(err)
	}
	w.sayAutoLocked(t.Context())
	if out := w.GetUIState().LastOutput; out != note {
		t.Fatalf("the notice is %q", out)
	}
	w.setOutput("", false)
	w.sayAutoLocked(t.Context())
	if out := w.GetUIState().LastOutput; out != "" {
		t.Fatalf("the notice came again: %q", out)
	}
}

func TestUsePlanWithoutAPlanIsPlainInManual(t *testing.T) {
	w := lockedConsole(t)
	_, err := w.marshalUsePlan(t.Context())
	if err == nil || plainCommandError("/marshal use-plan", err) != "There is no approved plan to run yet." {
		t.Fatalf("use-plan without a plan answered %v", err)
	}
}

// The terminal showing the notice does not take it from the page, a frame does
// not take it either, and the page's word ends it for good.
func TestAutoLockNoticeWaitsForAPage(t *testing.T) {
	w := lockedConsole(t)
	const note = "this project is now in Manual"
	if err := w.runtime.Store().RecordAutoLockNotice(t.Context(), w.runtime.ProjectID(), note, time.Now()); err != nil {
		t.Fatal(err)
	}
	w.sayAutoLocked(t.Context())
	w.keepAutoLockNotice(t.Context())
	first := w.webBoardFrame().ProjectNotice
	if first.Text != note || w.webBoardFrame().ProjectNotice != first {
		t.Fatalf("the page is told %+v", first)
	}
	if err := w.webNoticeShown(t.Context(), "another"); err != nil || w.webBoardFrame().ProjectNotice != first {
		t.Fatal("another notice's confirmation ended this one", err)
	}
	if err := w.webNoticeShown(t.Context(), first.ID); err != nil {
		t.Fatal(err)
	}
	w.keepAutoLockNotice(t.Context()) // as at the next start
	if again := w.webBoardFrame().ProjectNotice; again.ID != "" {
		t.Fatalf("the page is told again: %+v", again)
	}
}

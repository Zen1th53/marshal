//go:build linux

package tui

import (
	"context"
	"strings"
	"testing"

	"github.com/Zen1th53/marshal/internal/app/control"
	"github.com/Zen1th53/marshal/internal/settingscatalog"
)

func pressCell(t *testing.T, w *Workspace, label string, button int) {
	t.Helper()
	row, col := cellOf(t, w, 140, 40, label, 0)
	w.handleTerminalKey(t.Context(), KeyEvent{Type: KeyMouse, MouseRow: row, MouseColumn: col, MouseButton: button})
}

func TestClickSettingValues(t *testing.T) {
	w := consoleStatusWorkspace(t)
	mountPanelConsole(t, w, "owner")
	w.palette.OpenList(settingsList, settingRows([]settingscatalog.Row{{Key: "display-theme", Effective: "default", Applies: "next launch"}}, nil))
	pressCell(t, w, "display-theme", 0)
	if !w.palette.IsOpen() || w.composer.Text() != "" {
		t.Fatal("expected a value list with no command in the draft")
	}
	pressCell(t, w, "monochrome", 0)
	if out := w.GetUIState().LastOutput; !strings.Contains(out, "monochrome") || !strings.Contains(out, "next launch") {
		t.Fatal(out)
	}
}

func TestClickWorkerSettingsKeys(t *testing.T) {
	st, w := marshalOwnWorkspace(t, "claude")
	fakeClaudeCLI(t)
	w.screen, w.homeBoard = NewScreen(nil), true
	w.refreshBoardSettings(t.Context())
	mountPanelConsole(t, w, "owner")
	w.endOpening()
	w.palette.OpenList(settingsList, settingRows([]settingscatalog.Row{{Key: "claude-worker-model"}, {Key: "claude-worker-effort"}}, nil))
	statusPress(t, w, "\r")
	if !w.palette.IsOpen() || !strings.Contains(strings.Join(w.palette.Render(140, 40), ""), "opus") {
		t.Fatalf("worker models missing: %s, %s", strings.Join(w.palette.Render(140, 40), "\n"), w.GetUIState().LastOutput)
	}
	for i, a := range w.palette.filtered {
		if a.Title == "opus · low" {
			for range i {
				statusPress(t, w, "\x1b[B")
			}
			break
		}
	}
	statusPress(t, w, "\r")
	if m, e := marshalOwnStored(t, st, w).WorkerDefault("claude"); m != "opus" || e != "low" {
		t.Fatal(m, e, w.GetUIState().LastOutput)
	}
}

// A click on the model or the effort shows the values and saves nothing. The next
// one there saves the value it stands on.
func TestClickProviderChoices(t *testing.T) {
	st, w := marshalOwnWorkspace(t, "claude")
	w.homeBoard = true
	w.screen = NewScreen(nil)
	for _, c := range [][2]string{{"o  model", " opus  "}, {"e  effort", "high"}} {
		w.openPickerFor(w.marshalPickerConfig(t.Context(), []pickerCand{{provider: "claude"}}))
		before := marshalOwnStored(t, st, w)
		pressCell(t, w, c[0], 0)
		if after := marshalOwnStored(t, st, w); after.MarshalModel != before.MarshalModel || after.MarshalEffort != before.MarshalEffort {
			t.Fatalf("%s: the first click saved %q %q", c[0], after.MarshalModel, after.MarshalEffort)
		}
		if !w.palette.IsOpen() || w.marshalPickerOpen() {
			t.Fatalf("%s: no list of values", c[0])
		}
		pressCell(t, w, c[1], 0)
		if !strings.Contains(w.GetUIState().LastOutput, "next start") {
			t.Fatal(w.GetUIState().LastOutput)
		}
	}
	if got := marshalOwnStored(t, st, w); got.MarshalModel != "opus" || got.MarshalEffort != "high" {
		t.Fatal(got.MarshalModel, got.MarshalEffort)
	}
}

// A row that cannot be changed says why, telemetry takes one of two answers, and
// the list is there again after a value was saved.
func TestClickEverySettingAnswers(t *testing.T) {
	_, w := marshalOwnWorkspace(t, "claude")
	w.screen, w.homeBoard = NewScreen(nil), true
	w.refreshBoardSettings(t.Context())
	mountPanelConsole(t, w, "owner")
	w.endOpening()
	old := setTelemetry
	var set []bool
	setTelemetry = func(_ context.Context, _ string, on bool) error { set = append(set, on); return nil }
	t.Cleanup(func() { setTelemetry = old })
	w.settingsAgain(t.Context(), "", "")
	for _, a := range w.palette.filtered {
		if a.Disabled && a.Reason == "" {
			t.Errorf("the row %s says nothing", a.Title)
		}
	}
	list := func(rows ...settingscatalog.Row) { w.palette.OpenList(settingsList, settingRows(rows, nil)) }
	list(settingscatalog.Row{Key: "role-turn-timeout", Effective: "15m", LockedReason: "set before the start"})
	pressCell(t, w, "role-turn-timeout", 0)
	if frame := waitingFrame(w, 140, 40); w.palette.list == nil || w.palette.list.said != "Locked: set before the start." || !strings.Contains(frame, "Locked: set before the start.") {
		t.Fatalf("no reason:\n%s", frame)
	}
	list(settingscatalog.Row{Key: "telemetry", Effective: "true", Applies: "this launch"})
	pressCell(t, w, "telemetry", 0)
	if len(set) != 0 {
		t.Fatal("the first click changed the choice")
	}
	pressCell(t, w, "off", 0)
	if len(set) != 1 || set[0] || !w.palette.IsOpen() || !strings.Contains(waitingFrame(w, 140, 40), "Usage counts are off.") {
		t.Fatalf("set %v:\n%s", set, waitingFrame(w, 140, 40))
	}
	list(settingscatalog.Row{Key: "rework-limit", Effective: "2", Applies: "next goal"})
	pressCell(t, w, "rework-limit", 0)
	pressCell(t, w, "3", 0)
	if !w.palette.IsOpen() || w.palette.filtered[w.palette.Selected()].ID != "settings/rework-limit" || w.palette.list.said == "" {
		t.Fatalf("the list is gone:\n%s", waitingFrame(w, 140, 40))
	}
}

// While Auto is locked the list of the work modes shows it with its reason.
func TestClickTheLockedAutoOfTheWorkModes(t *testing.T) {
	lockAuto(t)
	w := consoleStatusWorkspace(t)
	mountPanelConsole(t, w, "owner")
	w.openSettingValues(t.Context(), settingscatalog.Row{Key: "work-mode", Effective: "manual", Applies: "next goal"}, "Work mode")
	pressCell(t, w, "Auto · Soon", 0)
	if !w.palette.IsOpen() || !strings.Contains(waitingFrame(w, 140, 40), "Auto is locked in this version") {
		t.Fatalf("no reason:\n%s", waitingFrame(w, 140, 40))
	}
}

func TestClickConsoleStatus(t *testing.T) {
	w := consoleStatusWorkspace(t)
	c := mountPanelConsole(t, w, "owner")
	for _, width := range []int{80, 140} {
		cellOf(t, w, width, 24, "Functions", 0)
		cellOf(t, w, width, 24, "Conversations", 0)
	}
	pressCell(t, w, "tab keys", 0)
	if !c.keys {
		t.Fatal("still typing")
	}
	pressCell(t, w, "Functions", 0)
	if !w.palette.IsOpen() {
		t.Fatal("Functions closed")
	}
	pressCell(t, w, "Settings", 35)
	if !w.palette.IsOpen() || w.palette.filtered[w.palette.Selected()].Title != "Settings" {
		t.Fatal("hover did not mark Settings")
	}
	pressCell(t, w, "Keys and commands", 0)
	if !w.boardHelp.Load() {
		t.Fatal("keys did not open")
	}
}

func TestClickConversations(t *testing.T) {
	w := consoleStatusWorkspace(t)
	mountPanelConsole(t, w, "owner")
	for _, fromMenu := range []bool{false, true} {
		if fromMenu {
			statusPress(t, w, "\x0b")
		}
		var got string
		old := commandSeen
		commandSeen = func(cmd string) { got = cmd }
		t.Cleanup(func() { commandSeen = old })
		pressCell(t, w, "Conversations", 0)
		if got != "/sessions" {
			t.Fatal(got)
		}
		w.closeBoardAnswer()
	}
}

func TestClickConversationRow(t *testing.T) {
	w := consoleStatusWorkspace(t)
	mountPanelConsole(t, w, "owner")
	rows := w.conversationRows(&control.SessionList{Sessions: []control.SessionEntry{{Session: "previous", Provider: "claude", Title: "Earlier discussion"}}})
	w.palette.OpenList(paletteList{title: "CONVERSATIONS"}, rows)
	var got string
	old := commandSeen
	commandSeen = func(cmd string) { got = cmd }
	t.Cleanup(func() { commandSeen = old })
	pressCell(t, w, "Earlier discussion", 0)
	if w.palette.IsOpen() || got != "/sessions open previous" {
		t.Fatal("one click should open the earlier conversation", got)
	}
}

func TestClickComposerMenus(t *testing.T) {
	options := func(label string) control.Choices {
		return control.Choices{Current: "first", Options: []control.Choice{{ID: "first"}, {ID: "second", Name: label}}}
	}
	w, h, _ := offeredComposer(t, control.SessionFacts{Provider: "claude", Model: options("New model"), Mode: options("Other mode"), Level: options("New level")})
	chooseWorkModeForTest(t, w)
	w.refreshBoardSettings(t.Context())
	w.screen, w.homeBoard = NewScreen(nil), true
	consoleViewCommand(t, w, t.Context(), "/view console")
	w.endOpening()
	w.focusNativeChat(true)
	for i, key := range []KeyType{KeyAltP, KeyShiftTab, KeyAltM} {
		w.handleTerminalKey(t.Context(), KeyEvent{Type: key})
		label := []string{"New model", "New level", "Other mode"}[i]
		pressCell(t, w, label, 35)
		if !strings.Contains(composerText(w), label) {
			t.Fatal(label, composerText(w))
		}
		if len(h.operations()) != i {
			t.Fatal("hover chose a value")
		}
		pressCell(t, w, label, 0)
		chatWaitFor(t, label, func() bool {
			w.chatLine.mu.Lock()
			defer w.chatLine.mu.Unlock()
			return w.chatLine.setting == "" && len(h.operations()) == i+1
		})
	}
	ops := h.operations()
	if ops[0] != (control.ChooseModel{Model: "second"}) || ops[1] != (control.ChooseLevel{Level: "second"}) || ops[2] != (control.ChooseMode{Mode: "second"}) {
		t.Fatal(ops)
	}
	composerType(t, w, "@doc")
	chatWaitFor(t, "file", func() bool { return strings.Contains(composerText(w), "a plan.md") })
	pressCell(t, w, "a plan.md", 0)
	if draft, _, _ := w.composerDraft(); !strings.Contains(draft, "a plan.md") {
		t.Fatal(draft)
	}
	statusPress(t, w, "\x15", "/")
	var got string
	old := commandSeen
	commandSeen = func(cmd string) { got = strings.TrimSpace(cmd) }
	t.Cleanup(func() { commandSeen = old })
	pressCell(t, w, "/agents", 0)
	if got != "/agents" {
		t.Fatal(got)
	}
}

func TestClickModeChoice(t *testing.T) {
	w := consoleStatusWorkspace(t)
	mountPanelConsole(t, w, "owner")
	pressCell(t, w, "manual", 0)
	if !w.palette.IsOpen() || !strings.Contains(strings.Join(w.palette.Render(140, 40), ""), "auto") {
		t.Fatal("no mode list")
	}
}

func TestClickCompletionWindow(t *testing.T) {
	w := consoleStatusWorkspace(t)
	mountPanelConsole(t, w, "owner")
	w.composer.SetText("@")
	w.composer.SetCursor(1)
	w.completionOpen = true
	w.completions = []string{"@one", "@two", "@three", "@four", "@five", "@six", "@seven", "@eight", "@nine", "@ten"}
	w.completionIndex = len(w.completions) - 1
	row, col := cellOf(t, w, 140, 40, "@three", 0)
	for _, button := range []int{35, 0} {
		w.handleTerminalKey(t.Context(), KeyEvent{Type: KeyMouse, MouseRow: row, MouseColumn: col, MouseButton: button})
		w.frameLinesFull(140, 40)
	}
	if got := strings.TrimSpace(w.composer.Text()); got != "@three" {
		t.Fatal("hover moved the row or the click missed", got)
	}
}

func TestWorkerLimitZeroChoice(t *testing.T) {
	if !editionExtreme {
		t.Skip("worker limits are fixed in this edition")
	}
	w := consoleStatusWorkspace(t)
	mountPanelConsole(t, w, "owner")
	w.openSettingValues(t.Context(), settingscatalog.Row{Key: "global-cap", Units: "workers", Effective: "12"}, "Workers")
	if !strings.Contains(strings.Join(w.palette.Render(140, 40), ""), "0 · Use the default limit") {
		t.Fatal("zero has no meaning in the list of values")
	}
}

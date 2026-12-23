package tui

import (
	"context"
	"os"
	"strings"
	"testing"
)

func consoleViewCommand(t *testing.T, w *Workspace, ctx context.Context, line string) string {
	t.Helper()
	reply, err := w.handleCommand(ctx, line)
	if err != nil {
		t.Fatal(err)
	}
	w.recordCommandResult(line, reply, nil)
	return reply
}

func TestConsoleActivationViews(t *testing.T) {
	w := consoleStatusWorkspace(t)
	ctx := t.Context()
	if w.palette.consoleStatus != nil || !w.boardVisible() {
		t.Fatal("unexpected default")
	}
	consoleViewCommand(t, w, ctx, "/view console extra")
	consoleViewCommand(t, w, context.WithValue(ctx, commandSourceKey{}, commandSourceWeb), "/view console")
	if w.palette.consoleStatus != nil {
		t.Fatal("non-terminal or malformed request activated Console")
	}
	anonymous := context.WithValue(ctx, settingsActorKey{}, "")
	for _, exit := range []string{"classic", "board"} {
		consoleViewCommand(t, w, anonymous, "/view Console")
		lines, _, _ := w.frameLinesFull(80, 24)
		c := w.palette.consoleStatus
		if c == nil || w.consoleMount != c || !strings.Contains(lines[23], "TYPE") || !w.boardVisible() {
			t.Fatal("explicit view did not open in TYPE")
		}
		statusPress(t, w, "\t", "S", "2")
		if !c.editor.Open || c.actor != "" || c.notice == "" {
			t.Fatal("anonymous actor did not get read-only status")
		}
		if _, err := os.Stat(c.path); !os.IsNotExist(err) {
			t.Fatal("anonymous edit created preferences")
		}
		reply := consoleViewCommand(t, w, ctx, "/view "+exit)
		if w.consoleMount != nil || w.palette.consoleStatus != nil || c.attention.w != nil || c.editor.Open {
			t.Fatal("opt-out retained Console state")
		}
		if w.boardClassic != (exit == "classic") || !strings.Contains(strings.ToLower(reply), exit) {
			t.Fatal("legacy selection changed", reply)
		}
	}
	statusPress(t, w, "\t")
	if !w.completionOpen {
		t.Fatal("Board Tab did not return to completion")
	}
}

func TestConsoleActivationAttachment(t *testing.T) {
	w := consoleStatusWorkspace(t)
	ctx := t.Context()
	w.uiEvents = make(chan func(), 1)
	if _, err := w.handleCommand(ctx, "/view console"); err != nil || w.palette.consoleStatus != nil || len(w.uiEvents) != 1 {
		t.Fatal("worker did not transfer selection to the terminal loop", err)
	}
	(<-w.uiEvents)()
	w.uiEvents = nil
	dvInbox(w, "one.example")
	statusPress(t, w, "\t", "y")
	c := w.consoleMount
	if c == nil || c.actor != "owner" || !c.attention.arm.armed {
		t.Fatal("painted request did not arm in KEYS")
	}
	consoleViewCommand(t, w, context.WithValue(t.Context(), settingsActorKey{}, "visitor"), "/view console")
	if c.attention.w != nil || c.attention.arm.armed || w.palette.consoleStatus.actor != "visitor" {
		t.Fatal("actor replacement reused the old decision")
	}
	statusPress(t, w, "y")
	if w.composer.Text() != "y" || len(w.boardInbox()) != 1 {
		t.Fatal("TYPE answered a pending card")
	}
	w.detachConsole()
	if w.consoleMount != nil || w.palette.consoleStatus != nil || w.composing() {
		t.Fatal("terminal detach retained input")
	}
	next := consoleStatusWorkspace(t)
	if next.palette.consoleStatus != nil {
		t.Fatal("new attachment inherited opt-in")
	}
	consoleViewCommand(t, next, t.Context(), "/view console")
	next.frameLinesFull(120, 40)
	if fresh := next.consoleMount; fresh == nil || fresh.keys || fresh.actor != "owner" || fresh.draft != "" || fresh.attention.arm.armed {
		t.Fatal("reconnect inherited state")
	}
}

func TestConsoleActivationDraft(t *testing.T) {
	w := consoleStatusWorkspace(t)
	consoleViewCommand(t, w, t.Context(), "/view console")
	statusPress(t, w, "S", "s", "i", "X", " ")
	w.handleTerminalKey(t.Context(), KeyEvent{Type: KeyPaste, Paste: "hello", Burst: true})
	w.handleTerminalKey(t.Context(), KeyEvent{Type: KeyLeft})
	const draft = "SsiX hello"
	c := w.consoleMount
	if c == nil || c.keys || c.draft+c.after != draft || c.after != "o" || c.editor.Open || w.stopAsk.Load() {
		t.Fatal("TYPE ran shortcuts or lost draft")
	}
	statusPress(t, w, "\x18")
	prompt, _, _ := w.frameLinesFull(120, 40)
	if !w.stopAsk.Load() || !strings.Contains(strings.Join(prompt, "\n"), "Press Ctrl+X again") {
		t.Fatal("draft hid Stop confirmation")
	}
	statusPress(t, w, "\x1b", "\t")
	lines, _, _ := w.frameLinesFull(120, 40)
	if w.composing() || !c.keys || !strings.Contains(lines[38], draft) || !strings.Contains(lines[39], "KEYS") {
		t.Fatal("KEYS did not retain draft")
	}
	statusPress(t, w, "S", "\t")
	if !c.editor.Open || !c.keys || w.completionOpen {
		t.Fatal("Tab escaped the status editor")
	}
	statusPress(t, w, "\x1b", "i", "!")
	if c.keys || w.composer.Text() != "SsiX hell!o" {
		t.Fatal("i lost the editing position")
	}
	statusPress(t, w, "\x1b", "s")
	if c.keys || !w.say.open.Load() || w.composer.Text() != "SsiX hell!o" {
		t.Fatal("Esc or Say lost draft")
	}
}

func TestConsoleActivationPriorities(t *testing.T) {
	for _, stop := range []string{"X", "\x18"} {
		w := consoleStatusWorkspace(t)
		consoleViewCommand(t, w, t.Context(), "/view console")
		statusPress(t, w, "/", "\t")
		c := w.palette.consoleStatus
		if c.keys || !w.completionOpen {
			t.Fatal("focus stole completion Tab")
		}
		statusPress(t, w, "\x1b", "\t", "\x0b", "S")
		if !w.palette.IsOpen() || !c.keys || c.editor.Open {
			t.Fatal("palette lost input")
		}
		statusPress(t, w, "\x1b", "S", stop)
		if !w.stopAsk.Load() || !c.editor.Open {
			t.Fatal("Stop bypassed confirmation")
		}
		statusPress(t, w, "\t")
		if w.stopAsk.Load() || !c.keys {
			t.Fatal("cancelling Stop switched focus")
		}
	}
}

func TestConsoleActivationTypedCommand(t *testing.T) {
	w := consoleStatusWorkspace(t)
	w.uiEvents = make(chan func(), 64)
	for _, cmd := range []string{"/view console", "/view board"} {
		for _, r := range cmd {
			statusPress(t, w, string(r))
		}
		statusPress(t, w, "\r")
		pumpUntil(t, w, cmd, func() bool { return w.GetUIState().LastCommand == cmd })
		lines, _, _ := w.frameLinesFull(80, 24)
		active := cmd == "/view console"
		if (w.consoleMount != nil) != active || strings.Contains(lines[23], "TYPE") != active {
			t.Fatalf("%s selected the wrong view", cmd)
		}
		if active {
			statusPress(t, w, "\x0b")
			if !w.palette.IsOpen() || !w.consoleMount.keys {
				t.Fatal("empty prompt did not open the palette in KEYS")
			}
			statusPress(t, w, "\x1b")
		}
	}
}

func TestConsoleActivationParkedInput(t *testing.T) {
	w := consoleStatusWorkspace(t)
	consoleViewCommand(t, w, t.Context(), "/view console")
	const payload = "one\ntwo\nthree\nfour"
	w.handleTerminalKey(t.Context(), KeyEvent{Type: KeyPaste, Paste: payload, Burst: true})
	w.composer.AddHistory("older")
	w.handleTerminalKey(t.Context(), KeyEvent{Type: KeyUp})
	statusPress(t, w, "\t")
	if w.composer.PendingPastes() != 0 || w.composer.savedBuffer != nil {
		t.Fatal("KEYS inherited the parked editor")
	}
	statusPress(t, w, "\t")
	w.handleTerminalKey(t.Context(), KeyEvent{Type: KeyDown})
	if w.composer.PendingPastes() != 1 || w.composer.expandPastes(w.composer.Text()) != payload {
		t.Fatal("history navigation lost the parked paste")
	}
	statusPress(t, w, "a", "b")
	w.handleTerminalKey(t.Context(), KeyEvent{Type: KeyLeft})
	statusPress(t, w, "\x0b")
	if w.palette.IsOpen() || !strings.HasSuffix(w.composer.Text(), "a") {
		t.Fatal("Ctrl+K lost its editing action")
	}
	statusPress(t, w, "\x12", "\x1b")
	if w.composer.IsSearchMode() || w.consoleMount.keys || !strings.HasSuffix(w.composer.Text(), "a") {
		t.Fatal("Esc did not leave history search in TYPE")
	}
	statusPress(t, w, "\t")
	w.detachConsole()
	if w.composer.PendingPastes() != 0 || w.composing() || w.composer.savedBuffer != nil {
		t.Fatal("detach retained parked input")
	}
}

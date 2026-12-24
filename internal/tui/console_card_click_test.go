//go:build linux

package tui

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/Zen1th53/marshal/internal/app"
	"github.com/Zen1th53/marshal/internal/board/vm"
	"github.com/Zen1th53/marshal/internal/marshal"
	"github.com/Zen1th53/marshal/internal/model"
	"github.com/Zen1th53/marshal/internal/permission"
	"github.com/Zen1th53/marshal/internal/tui/board/console"
)

func cardFrame(w *Workspace) string { return plainFrame(w, 140, 40) }

// A reason that the owner has begun survives every click beside it, also one
// that opens a list or gives the keys back to the message box.
func TestClickNeverLosesAWrittenReason(t *testing.T) {
	w := consoleStatusWorkspace(t)
	w.v2m.running = true
	c := mountPanelConsole(t, w, "owner")
	req := permission.Request{Kind: app.MarshalToolPermissionKind, Object: "read", Who: "Marshal", SourceOccurrence: "first"}
	w.permissions.inbox = []permission.Request{req}
	pressCell(t, w, "Deny with a reason", 0)
	w.handleTerminalKey(t.Context(), KeyEvent{Type: KeyPaste, Paste: "not this file"})
	kept := func(after string) {
		t.Helper()
		if s := cardFrame(w); !strings.Contains(s, "Reason then Enter: not this file") {
			t.Fatalf("%s: the reason is gone\n%s", after, s)
		}
	}
	kept("typing")
	pressCell(t, w, "Allow marshal-tool", 0)
	kept("a click on the card")
	w.handleTerminalKey(t.Context(), KeyEvent{Type: KeyMouse, MouseRow: 3, MouseColumn: 9, MouseButton: 64})
	kept("the wheel")
	pressCell(t, w, "Functions", 0)
	if !w.palette.IsOpen() {
		t.Fatal("Functions stayed closed")
	}
	w.handleTerminalKey(t.Context(), KeyEvent{Type: KeyEsc})
	kept("Functions")
	pressCell(t, w, "KEYS", 0)
	kept("the message box")
	if c.keys {
		t.Fatal("the message box has no keys")
	}
	pressCell(t, w, "Reason then Enter", 0)
	statusPress(t, w, "!")
	if s := cardFrame(w); !strings.Contains(s, "not this file!") || len(w.boardInbox()) != 1 {
		t.Fatalf("the reason does not go on\n%s", s)
	}
	pressCell(t, w, "esc cancel", 0)
	if s := cardFrame(w); strings.Contains(s, "not this file") || !strings.Contains(s, "Deny with a reason") {
		t.Fatalf("cancel\n%s", s)
	}
	pressCell(t, w, "Deny with a reason", 0)
	w.handleTerminalKey(t.Context(), KeyEvent{Type: KeyPaste, Paste: "no"})
	pressCell(t, w, "enter confirm", 0)
	if len(w.boardInbox()) != 0 {
		t.Fatalf("not confirmed\n%s", cardFrame(w))
	}
}

// The diff opens, turns to its next file, reads on and closes by the mouse, and
// an answer that comes under the mouse then does not take the next click.
func TestClickCardDiff(t *testing.T) {
	for _, cols := range []int{80, 140} {
		w := typingWorkspace(t)
		defer w.Close()
		task := &w.state.Marshal.run.Tasks[0]
		task.BaseCommit, task.ResultCommit = "base", "result"
		req := permission.Request{Kind: "marshal-command", RunID: w.state.Marshal.RunID, Object: "/marshal accept " + task.PlanTaskID, ApprovalBinding: app.TaskCommandDigest(*task)}
		w.permissions.inbox = []permission.Request{req}
		c := mountTestAttention(w)
		diff := "diff --git a/one b/one\n+first\ndiff --git a/two b/two\n+second\n"
		c.attention.evidence = w.attentionFiles(permissionCardKey(req), marshal.HandIn{BaseCommit: "base", ResultCommit: "result", Diff: diff})
		press := func(text string) {
			t.Helper()
			row, col := cellOf(t, w, cols, 40, text, 0)
			w.handleTerminalKey(t.Context(), KeyEvent{Type: KeyMouse, MouseRow: row, MouseColumn: col})
		}
		see := func(want string) {
			t.Helper()
			if s := plainFrame(w, cols, 40); !strings.Contains(s, want) {
				t.Fatalf("%d columns, no %q\n%s", cols, want, s)
			}
		}
		press("open diff")
		see("+ first")
		press("] files")
		see("+ second")
		press("[ ] files")
		see("+ first")
		press("1 of 2")
		see("+ second")
		press("close")
		see("open diff")
		if len(w.boardInbox()) != 1 {
			t.Fatal("a click on the diff answered the card")
		}
	}
}

func TestAnswerUnderTheMouseWaitsAgain(t *testing.T) {
	var m boardHitMap
	yes := boardHit{kind: hitConsoleAnswer, row: 5, x0: 4, x1: 20, id: "card", action: 'y'}
	m.set([]boardHit{yes})
	if !m.hits[0].since.IsZero() {
		t.Fatal("the card's own wait is enough")
	}
	m.set([]boardHit{{kind: hitKey, row: 5, x0: 4, x1: 15, id: "card:" + console.SpotDiff, free: true}, {kind: hitConsoleAnswer, row: 4, x0: 4, x1: 20, id: "card", action: 'y'}})
	m.set([]boardHit{yes})
	if m.hits[0].since.IsZero() || time.Since(m.hits[0].since) > time.Minute {
		t.Fatal("an answer that moved under the mouse takes the click")
	}
}

// A click on Return opens a note, and the note goes with the hand-in. A
// command that still runs keeps the note.
func TestClickReturnWithANote(t *testing.T) {
	w, _ := waitingConsole(t, true)
	waitingManual(w, marshal.HandedIn)
	if text := waitingFrame(w, 120, 40); !strings.Contains(text, "review order-1") || !strings.Contains(text, "n Return with a note") {
		t.Fatal(text)
	}
	clickAnswer(t, w, 'n')
	for _, r := range "Say X" {
		w.handleTerminalKey(t.Context(), KeyEvent{Type: KeyRune, Rune: r})
	}
	busy := func(on bool) { w.commandBusy.Store(on) }
	busy(true)
	press := func(label string) {
		row, col := cellOf(t, w, 120, 40, label, 0)
		w.handleTerminalKey(t.Context(), KeyEvent{Type: KeyMouse, MouseRow: row, MouseColumn: col})
	}
	press("enter confirm")
	if text := waitingFrame(w, 120, 40); !strings.Contains(text, "What to change, then Enter: Say X") || !strings.Contains(text, "still running") {
		t.Fatalf("the note is gone:\n%s", text)
	}
	busy(false)
	press("enter confirm")
	want := "/marshal return RUN-waiting/order-1"
	pumpUntil(t, w, want, func() bool { return w.GetUIState().LastCommand == want })
	if strings.Contains(waitingFrame(w, 120, 40), "What to change") {
		t.Fatal("the note stays open")
	}
}

// The next step of a Manual goal is an answer on the card, not a command to type.
func TestClickNextStepOfAGoal(t *testing.T) {
	for _, stage := range []struct{ label, command string }{
		{"Draft the requirements and design", "/marshal plan"}, {"Draft the architecture", "/marshal architecture"}, {"Plan the tasks", "/marshal tasks"},
	} {
		w, _ := waitingConsole(t, true)
		w.manualModeSeen.Store(true)
		w.mu.Lock()
		w.state.Goal = model.GoalContract{ID: "goal", DesiredOutcome: "Build a report"}
		w.mu.Unlock()
		text := waitingFrame(w, 120, 40)
		if !strings.Contains(text, "What comes next for your goal?") || strings.Contains(text, manualNextStep[:20]) || strings.Contains(text, "wait for you") {
			t.Fatalf("one card with the answers is wanted\n%s", text)
		}
		row, col := cellOf(t, w, 120, 40, stage.label, 0)
		w.handleTerminalKey(t.Context(), KeyEvent{Type: KeyMouse, MouseRow: row, MouseColumn: col})
		pumpUntil(t, w, stage.command, func() bool { return w.GetUIState().LastCommand == stage.command })
	}
}

func TestClickStatusWords(t *testing.T) {
	w := consoleStatusWorkspace(t)
	c := mountPanelConsole(t, w, "owner")
	word := func(id string) {
		t.Helper()
		w.frameLines(140, 40)
		w.consolePointer(t.Context(), KeyEvent{}, true)
		w.boardHits.set([]boardHit{{kind: hitConsoleStatus, x1: 5, id: id}})
		w.handleTerminalKey(t.Context(), KeyEvent{Type: KeyMouse, MouseRow: 1, MouseColumn: 1})
	}
	word("branch")
	if c.editor.Open || c.panels.Open() || !strings.Contains(w.GetUIState().LastOutput, "Edit the status line") {
		t.Fatal("the branch opened something")
	}
	for _, id := range []string{"task", "limits"} {
		word(id)
		if c.editor.Open || !c.panels.Open() {
			t.Fatalf("%s opened no page: %q", id, w.GetUIState().LastOutput)
		}
		c.closePanels()
	}
	before := c.editor.Preference.Advanced
	word("advanced")
	w.frameLines(140, 40)
	if c.editor.Preference.Advanced == before {
		t.Fatal("Advanced did not switch")
	}
	// The editor: a preset, a segment, and the way out.
	w.consoleTakeKeys(t.Context(), c)
	statusPress(t, w, "S")
	on := c.editor.Preference.Layout[1].Enabled
	name := vm.StatusLabels()[c.editor.Preference.Layout[1].ID]
	pressCell(t, w, name, 0)
	if c.editor.Preference.Layout[1].Enabled == on || c.editor.Selected != 1 {
		t.Fatalf("a click on %q changed nothing\n%s", name, cardFrame(w))
	}
	pressCell(t, w, vm.StatusPresets()[0].Name, 0)
	if vm.PreviewStatus(c.editor.Preference.Layout).PresetID != vm.StatusPresets()[0].ID {
		t.Fatal("the preset was not taken")
	}
	pressCell(t, w, "esc close", 0)
	if c.editor.Open {
		t.Fatal("the editor stays open")
	}
}

// The locked Auto says why, in place.
func TestClickLockedAuto(t *testing.T) {
	t.Cleanup(marshal.SetAutoOpenForTests(false))
	w := consoleStatusWorkspace(t)
	mountPanelConsole(t, w, "owner")
	w.boardSettings.workMode, w.boardSettings.chooseWorkMode = "", true
	pressCell(t, w, lockedAutoLabel, 0)
	if s := cardFrame(w); !strings.Contains(s, "Auto is locked") {
		t.Fatal(s)
	}
}

// The page about Node.js answers nothing: the card can still be closed.
func TestClickNodeHelpKeepsTheCard(t *testing.T) {
	desk := useDesk(t, needNode)
	before, env := openHelpPage, v2Getenv
	t.Cleanup(func() { openHelpPage, v2Getenv = before, env })
	v2Getenv = func(name string) string { return map[string]string{"DISPLAY": ":1"}[name] }
	opened := 0
	openHelpPage = func(context.Context, string) error { opened++; return nil }
	w := consoleStatusWorkspace(t)
	mountPanelConsole(t, w, "owner")
	pressCell(t, w, "How to get Node.js", 0)
	if s := cardFrame(w); opened != 1 || !strings.Contains(s, "is open in your browser") || !strings.Contains(s, "How to get Node.js") {
		t.Fatalf("opened %d\n%s", opened, s)
	}
	pressCell(t, w, "2 close", 0)
	if got := strings.Join(desk.asked, ", "); got != "close codex" {
		t.Fatalf("asked %q\n%s", got, cardFrame(w))
	}
}

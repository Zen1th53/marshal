//go:build linux

package tui

import (
	"strings"
	"testing"
	"time"

	"github.com/Zen1th53/marshal/internal/app"
	"github.com/Zen1th53/marshal/internal/marshal"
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

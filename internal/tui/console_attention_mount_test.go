//go:build linux

package tui

import (
	"strings"
	"testing"

	"github.com/Zen1th53/marshal/internal/app"
	"github.com/Zen1th53/marshal/internal/marshal"
	"github.com/Zen1th53/marshal/internal/permission"
	"github.com/Zen1th53/marshal/internal/tui/board/model"
	"github.com/rivo/uniseg"
)

func mountTestAttention(w *Workspace) *consoleStatus {
	c := newConsoleStatus("owner")
	c.keys, c.draft = true, "saved draft"
	w.palette.consoleStatus = c
	w.paintHome(boardVisual{theme: w.theme}, 80, 24)
	return c
}

func TestConsoleAttentionMountHome(t *testing.T) {
	w := consoleStatusWorkspace(t)
	w.v2m.running = true // no provider check: its result is one more waiting line
	dvInbox(w, "one.example", "two.example")
	c := mountTestAttention(w)
	for _, size := range []struct {
		cols, rows int
		mode       ThemeMode
	}{{80, 24, ThemeDefault}, {120, 40, ThemeLight}, {48, 30, ThemeNoColor}} {
		v := boardVisual{theme: NewTheme(size.mode, size.mode != ThemeNoColor, false)}
		frame := w.paintHome(v, size.cols, size.rows)
		if len(frame) != size.rows {
			t.Fatal("card changed frame height")
		}
		for i, row := range frame {
			if uniseg.StringWidth(StripANSI(row)) != size.cols {
				t.Fatalf("bad width on row %d at %d columns", i, size.cols)
			}
		}
		text := StripANSI(strings.Join(frame, "\n"))
		if strings.Count(text, "2 wait for you") != 1 || !strings.Contains(text, "1 of 2") ||
			!strings.Contains(frame[size.rows-2], c.draft) || !strings.Contains(frame[size.rows-1], "KEYS") {
			t.Fatal(text)
		}
	}
	w.handleTerminalKey(t.Context(), KeyEvent{Type: KeyRight})
	if !strings.Contains(strings.Join(w.paintHome(boardVisual{theme: w.theme}, 80, 24), "\n"), "two.example") {
		t.Fatal("repaint lost pending selection")
	}
	statusPress(t, w, "y")
	if !c.attention.arm.armed {
		t.Fatal("visible card did not arm")
	}
	next := mountTestAttention(w)
	if c.attention.w != nil || c.attention.dock.Target().Kind != "" || next.attention.arm.armed {
		t.Fatal("new attachment retained previous binding")
	}
	w.palette.consoleStatus = nil
	frame := w.paintHome(boardVisual{theme: w.theme}, 80, 24)
	if next.attention.w != nil || w.consoleMount != nil || strings.Contains(frame[23], "KEYS") {
		t.Fatal("detach left a card on legacy Home")
	}
	statusPress(t, w, "s")
	if !w.composing() {
		t.Fatal("legacy say shortcut lost")
	}
}

func TestConsoleAttentionMountReceipt(t *testing.T) {
	w, runtime := realControlWorkspace(t, "SESSION-attention-mount")
	w.homeBoard = true
	w.terminal = NewTerminal(strings.NewReader(""), &strings.Builder{})
	w.screen = NewScreen(w.terminal)
	req := permission.Request{Kind: "read", Object: t.TempDir(), Scope: "one run", Who: "Marshal"}
	w.permissions.inbox = []permission.Request{req}
	c := mountTestAttention(w)
	statusPress(t, w, "\r", "n")
	if !c.attention.arm.armed || len(w.boardInbox()) != 1 {
		t.Fatal("expected pending denial after plain Enter and n")
	}
	req.Object = t.TempDir()
	w.permissions.inbox = []permission.Request{req}
	statusPress(t, w, "\r")
	if len(w.boardInbox()) != 1 || c.attention.dock.Target().Revision != permissionCardKey(req) {
		t.Fatal("confirmation followed a replacement")
	}
	statusPress(t, w, "n", "\r")
	events, err := runtime.Store().ListEvents(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	count := 0
	for _, event := range events {
		if event.Type == "PERMISSION_DECIDED" {
			count++
			if !strings.Contains(event.Data["source"].(string), model.NewInboxItem(req).Canonical) {
				t.Fatal("receipt was for the stale request")
			}
		}
	}
	if count != 1 || len(w.boardInbox()) != 0 {
		t.Fatalf("got %d receipts and %d pending", count, len(w.boardInbox()))
	}
}

func TestConsoleAttentionMountNote(t *testing.T) {
	w := consoleStatusWorkspace(t)
	req := permission.Request{Kind: "project-contract", Object: "revision 2", Who: "Marshal", SourceOccurrence: "first"}
	w.permissions.inbox = []permission.Request{req}
	c := mountTestAttention(w)
	statusPress(t, w, "n")
	w.handleTerminalKey(t.Context(), KeyEvent{Type: KeyPaste, Paste: model.NewInboxItem(req).Canonical})
	statusPress(t, w, "\r")
	w.handleTerminalKey(t.Context(), KeyEvent{Type: KeyPaste, Paste: "review "})
	statusPress(t, w, "s")
	paint := func() string { return strings.Join(w.paintHome(boardVisual{theme: w.theme}, 80, 24), "\n") }
	if !strings.Contains(paint(), "Reason then Enter: review s") || w.composing() {
		t.Fatal("note went to the shell")
	}
	req.SourceOccurrence = "second"
	w.permissions.inbox = []permission.Request{req}
	statusPress(t, w, "\r")
	if strings.Contains(paint(), "review s") || c.attention.dock.Target().Call != "second" {
		t.Fatal("new occurrence inherited a note")
	}
}

func TestConsoleAttentionMountGuards(t *testing.T) {
	w := consoleStatusWorkspace(t)
	dvInbox(w, "one.example")
	c := mountTestAttention(w)
	c.keys = false
	frame := w.paintHome(boardVisual{theme: w.theme}, 80, 24)
	if !strings.Contains(strings.Join(frame, "\n"), "tab y enter") || c.focused {
		t.Fatal("TYPE did not leave the pending card passive")
	}
	w.composer.SetText("draft")
	statusPress(t, w, "y")
	if c.attention.arm.armed || w.composer.Text() != "drafty" {
		t.Fatal("TYPE input intercepted")
	}
	w.composer.SetText("")
	c.keys = true
	w.paintHome(boardVisual{theme: w.theme}, 80, 24)
	statusPress(t, w, "\x0b", "n")
	if !w.palette.IsOpen() || c.attention.arm.armed {
		t.Fatal("palette input intercepted")
	}
	w.palette.Close()
	w.paintHome(boardVisual{theme: w.theme}, 80, 24)
	statusPress(t, w, "S", "2")
	if !c.editor.Open || c.attention.arm.armed {
		t.Fatal("status editor lost priority")
	}
	statusPress(t, w, "\x1b")
	w.boardClassic = true
	classic, _, _ := w.frameLinesFull(80, 24)
	if strings.Contains(strings.Join(classic, "\n"), c.draft) || w.focusedConsoleAttention(runeKey('y')) != nil {
		t.Fatal("classic exposed card input")
	}
}

func TestConsoleAttentionMountStop(t *testing.T) {
	for _, key := range []string{"X", "\x18"} {
		w := consoleStatusWorkspace(t)
		dvInbox(w, "one.example")
		c := mountTestAttention(w)
		statusPress(t, w, "n", key)
		if !w.stopAsk.Load() || c.attention.arm.armed {
			t.Fatal("Stop did not replace pending answer")
		}
		statusPress(t, w, "y")
		if w.stopAsk.Load() || c.attention.arm.armed || len(w.boardInbox()) != 1 {
			t.Fatal("Stop cancellation answered a card")
		}
	}
}

func TestConsoleAttentionMountEvidence(t *testing.T) {
	w := typingWorkspace(t)
	defer w.Close()
	p := w.state.Marshal
	task := &p.run.Tasks[0]
	task.BaseCommit, task.ResultCommit = "base", "result"
	req := permission.Request{Kind: "marshal-command", RunID: p.RunID, Object: "/marshal accept " + task.PlanTaskID, ApprovalBinding: app.TaskCommandDigest(*task)}
	w.permissions.inbox = []permission.Request{req}
	c := mountTestAttention(w)
	if c.loaded.Tree != "" || c.attention.dock.Target().Tree != "result" {
		t.Fatal("paint attempted a load or lost the reviewed tree")
	}
	if w.refreshConsoleEvidence(t.Context()) || c.loaded.Tree != "result" {
		t.Fatal("unexpected evidence without retained hand-in")
	}
	c.attention.evidence = w.attentionFiles(permissionCardKey(req), marshal.HandIn{BaseCommit: "base", ResultCommit: "result", Diff: "diff --git a/example b/example\n+reviewed line\n"})
	v := boardVisual{theme: NewTheme(ThemeLight, true, false)}
	w.paintHome(v, 120, 40)
	statusPress(t, w, "d")
	draw := func() string { return StripANSI(strings.Join(w.paintHome(v, 120, 40), "\n")) }
	if text := draw(); !strings.Contains(text, "+ reviewed line") || strings.Count(text, "wait for you") != 1 {
		t.Fatal(text)
	}
	task.ResultCommit = "changed"
	if strings.Contains(draw(), "+ reviewed line") {
		t.Fatal("evidence survived a changed tree")
	}
}

func TestConsoleAttentionToolReason(t *testing.T) {
	for _, click := range []bool{true, false} {
		w := consoleStatusWorkspace(t)
		req := permission.Request{Kind: app.MarshalToolPermissionKind, Object: "read", Who: "Marshal", SourceOccurrence: "first"}
		w.permissions.inbox = []permission.Request{req}
		c := newConsoleStatus("owner")
		c.focus = &consoleFocus{keys: !click}
		c.keys = !click
		w.palette.consoleStatus = c
		var hits []boardHit
		frame := w.paintHome(boardVisual{theme: w.theme, hits: &hits}, 80, 24)
		var button boardHit
		for _, h := range hits {
			if h.kind == hitToolReason {
				button = h
			}
		}
		if !strings.Contains(StripANSI(frame[button.row]), "Deny with a reason") {
			t.Fatal(StripANSI(strings.Join(frame, "\n")))
		}
		if click {
			w.boardHits.set(hits)
			event := KeyEvent{Type: KeyMouse, MouseRow: button.row + 1, MouseColumn: button.x0 + 1}
			w.handleTerminalKey(t.Context(), event)
			event.MouseRelease = true
			w.handleTerminalKey(t.Context(), event)
		} else {
			statusPress(t, w, "r")
		}
		text := StripANSI(strings.Join(w.paintHome(boardVisual{theme: w.theme}, 80, 24), "\n"))
		if !strings.Contains(text, "Reason then Enter") || len(w.boardInbox()) != 1 {
			t.Fatal(text)
		}
	}
}

func TestUnreviewedMouseTargets(t *testing.T) {
	w := typingWorkspace(t)
	defer w.Close()
	task := &w.state.Marshal.run.Tasks[0]
	task.ResultCommit = "result"
	task.ReviewWait = &marshal.ReviewWait{Commit: "result", Attempt: app.MarshalReviewAttempt(*task), Provider: "codex", Reason: "could not run: exit status 1"}
	c := mountTestAttention(w)
	for _, keys := range []bool{true, false} {
		c.keys = keys
		var hits []boardHit
		lines := w.paintHome(boardVisual{theme: w.theme, hits: &hits}, 120, 40)
		count := 0
		for _, h := range hits {
			if h.review == nil {
				continue
			}
			count++
			if !strings.Contains(StripANSI(lines[h.row]), h.review.Choice.Label) {
				t.Fatalf("wrong button %v on %s", h, lines[h.row])
			}
			saved := task.ReviewWait
			task.ReviewWait = nil
			if !c.attention.submit(*h.review).Stale {
				t.Fatal("old click still works")
			}
			task.ReviewWait = saved
		}
		if count < 2 {
			t.Fatalf("no review buttons %d: %s", count, strings.Join(lines, "\n"))
		}
	}
}

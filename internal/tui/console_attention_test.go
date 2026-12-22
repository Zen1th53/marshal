//go:build linux

package tui

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/Zen1th53/marshal/internal/app"
	"github.com/Zen1th53/marshal/internal/centreproc"
	"github.com/Zen1th53/marshal/internal/marshal"
	"github.com/Zen1th53/marshal/internal/permission"
	"github.com/Zen1th53/marshal/internal/tui/board/console"
	"github.com/Zen1th53/marshal/internal/tui/board/model"
)

func attentionPaint(a *consoleAttention, keys bool) string {
	return strings.Join(a.render(console.ThreadView{Cols: 80, Rows: 20, Plain: true}, keys), "\n")
}

func attentionPress(a *consoleAttention, e KeyEvent) bool {
	a.w.countKey(e)
	took := a.handle(e, true, false)
	attentionPaint(a, true)
	return took
}

func TestConsoleAttentionQueue(t *testing.T) {
	w := quitTestWorkspace(t)
	w.v2m.running = true // no provider check: its result is one more waiting line
	defer w.Close()
	a := consoleAttention{w: w}
	reqs := dvInbox(w, "one.example", "two.example", "one.example")
	if s := attentionPaint(&a, false); !strings.Contains(s, "1 of 2") || !strings.Contains(s, "tab y enter") {
		t.Fatal(s)
	}
	enter := KeyEvent{Type: KeyEnter}
	if a.handle(runeKey('y'), false, false) || a.handle(enter, false, false) {
		t.Fatal("consumed TYPE input")
	}
	attentionPaint(&a, true)
	if !attentionPress(&a, KeyEvent{Type: KeyRight}) || a.dock.Target().Revision != permissionCardKey(reqs[1]) {
		t.Fatal("wrong second request")
	}
	dvInbox(w, "two.example", "one.example")
	if s := attentionPaint(&a, true); !strings.Contains(s, "1 of 2") || !strings.Contains(s, "two.example") {
		t.Fatal(s)
	}
	if a.handle(runeKey('y'), true, true) || attentionPress(&a, runeKey('o')) || attentionPress(&a, runeKey('s')) {
		t.Fatal("took a shell binding")
	}
	attentionPress(&a, runeKey('y'))
	dvInbox(w, "one.example")
	if !attentionPress(&a, enter) || !strings.Contains(attentionPaint(&a, true), "Request changed or closed.") {
		t.Fatal("Enter followed a replaced request")
	}
	a.dispose()
	if a.handle(enter, true, false) || attentionPaint(&a, true) != "" || a.dock.Target() != (console.AttentionID{}) {
		t.Fatal("disposed session kept its handler")
	}
}

func TestConsoleAttentionInboxReceipt(t *testing.T) {
	w, runtime := realControlWorkspace(t, "SESSION-attention-inbox")
	a := consoleAttention{w: w}
	req := permission.Request{Kind: "read", Object: t.TempDir(), Scope: "one run", Who: "Marshal"}
	w.permissions.inbox = []permission.Request{req}
	attentionPaint(&a, true)
	enter := KeyEvent{Type: KeyEnter}
	attentionPress(&a, enter)
	attentionPress(&a, KeyEvent{Type: KeyRune, Rune: 'y', Burst: true})
	attentionPress(&a, enter)
	if len(w.boardInbox()) != 1 {
		t.Fatal("plain Enter or burst decided")
	}
	attentionPress(&a, runeKey('n'))
	attentionPress(&a, enter)
	attentionPress(&a, enter)
	events, err := runtime.Store().ListEvents(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	count := 0
	for _, event := range events {
		if event.Type == "PERMISSION_DECIDED" {
			count++
			if !strings.Contains(event.Data["source"].(string), model.NewInboxItem(req).Canonical) {
				t.Fatal("receipt lost request binding")
			}
		}
	}
	if count != 1 || len(w.boardInbox()) != 0 {
		t.Fatalf("got %d receipts, pending %d", count, len(w.boardInbox()))
	}
}

func TestConsoleAttentionReturn(t *testing.T) {
	w, runtime := realControlWorkspace(t, "SESSION-attention-return")
	a := consoleAttention{w: w}
	req := permission.Request{Kind: "project-contract", Object: "revision 2", Who: "Marshal", SourceOccurrence: "old"}
	w.permissions.inbox = []permission.Request{req}
	attentionPaint(&a, true)
	enter := KeyEvent{Type: KeyEnter}
	note := func(text string) {
		attentionPress(&a, runeKey('n'))
		attentionPress(&a, KeyEvent{Type: KeyPaste, Paste: model.NewInboxItem(req).Canonical})
		attentionPress(&a, enter)
		attentionPress(&a, KeyEvent{Type: KeyPaste, Paste: text})
		if s := attentionPaint(&a, true); !strings.Contains(s, "Reason then Enter: "+text) {
			t.Fatal(s)
		}
	}
	note("discard me")
	req.SourceOccurrence = "new"
	w.permissions.inbox = []permission.Request{req}
	attentionPress(&a, enter)
	if s := attentionPaint(&a, true); strings.Contains(s, "discard me") || a.dock.Target().Call != "new" {
		t.Fatal(s)
	}
	note("revise scope")
	attentionPress(&a, enter)
	events, err := runtime.Store().ListEvents(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	// This request has no backing contract journal. The runtime must
	// refuse it, including in editions without contract support.
	for _, event := range events {
		if event.Type == "PERMISSION_DECIDED" {
			t.Fatal("unbound return produced a receipt")
		}
	}
	if s := attentionPaint(&a, true); len(w.boardInbox()) != 1 || strings.Contains(s, "Reason then Enter") {
		t.Fatal(s)
	}
}

func TestConsoleAttentionExpiry(t *testing.T) {
	w := quitTestWorkspace(t)
	w.v2m.running = true // no provider check: its result is one more waiting line
	defer w.Close()
	a := consoleAttention{w: w}
	req := permission.Request{Kind: "read", Object: "credential", ReadOncePath: "credential", ReadOnceUntil: time.Now().Add(time.Minute).UnixNano()}
	w.permissions.inbox = []permission.Request{req}
	attentionPaint(&a, true)
	if a.dock.Target().Expires.UnixNano() != req.ReadOnceUntil {
		t.Fatal("deadline lost")
	}
	attentionPress(&a, runeKey('y'))
	w.permissions.inbox[0].ReadOnceUntil = time.Now().Add(-time.Minute).UnixNano()
	if !attentionPress(&a, KeyEvent{Type: KeyEnter}) || a.dock.Target() != (console.AttentionID{}) {
		t.Fatal("expired request remained actionable")
	}
}

func TestConsoleAttentionAsk(t *testing.T) {
	w, _, tr := boardWithNativeChat(t)
	p, err := parseMarshalProposal(askProposalLine(exampleAskQuestion, exampleAskChoices))
	if err != nil {
		t.Fatal(err)
	}
	w.openAsk(p)
	a := consoleAttention{w: w}
	attentionPaint(&a, true)
	enter := KeyEvent{Type: KeyEnter}
	attentionPress(&a, enter)
	attentionPress(&a, runeKey('2'))
	if w.currentAsk() == nil || len(tr.sentTurns()) != 0 {
		t.Fatal("answered before confirmation")
	}
	attentionPress(&a, enter)
	chatWaitFor(t, "numbered answer", func() bool { return len(tr.sentTurns()) == 1 })
	if got := tr.sentTurns(); got[0] != "leave it" || w.currentAsk() != nil {
		t.Fatal("wrong answer or still pending")
	}
}

func TestConsoleAttentionProviderHomes(t *testing.T) {
	w := quitTestWorkspace(t)
	defer w.Close()
	a := consoleAttention{w: w}
	const secret = "hidden-home-value"
	w.state.KnownSecrets = []string{secret}
	w.remoteProviderHomes = centreproc.HomeRestartState{Revision: "old", Changes: []centreproc.HomeChange{{Name: "CODEX_HOME", Old: secret, New: "next"}}}
	var decisions []centreproc.HomeRestartDecision
	w.UseHostProviderHomes(nil, func(_ context.Context, d centreproc.HomeRestartDecision) (centreproc.HomeRestartState, error) {
		decisions = append(decisions, d)
		return centreproc.HomeRestartState{Kept: true}, nil
	})
	if s := attentionPaint(&a, true); strings.Contains(s, secret) || !strings.Contains(s, "Keep current homes") || strings.Contains(s, "Switch") {
		t.Fatal(s)
	}
	enter := KeyEvent{Type: KeyEnter}
	attentionPress(&a, runeKey('y'))
	w.remoteProviderHomes.Revision = "new"
	attentionPress(&a, enter)
	attentionPress(&a, enter)
	if len(decisions) != 0 {
		t.Fatal("restarted without a current confirmation")
	}
	attentionPress(&a, runeKey('n'))
	attentionPress(&a, enter)
	if len(decisions) != 1 || decisions[0].Restart || decisions[0].Revision != "new" {
		t.Fatal("wrong home decision")
	}
}

func TestConsoleAttentionStop(t *testing.T) {
	for _, mode := range []marshal.WorkMode{marshal.WorkModeManual, marshal.WorkModeAuto} {
		for _, key := range []KeyEvent{{Type: KeyCtrlX}, runeKey('X')} {
			w := typingWorkspace(t)
			t.Cleanup(w.Close)
			w.state.Marshal.run.Settings.WorkMode = mode
			a := consoleAttention{w: w}
			attentionPaint(&a, true)
			key.At = time.Now()
			if !attentionPress(&a, key) || !w.stopAsk.Load() {
				t.Fatal("missing Stop confirmation")
			}
			w.handleTerminalKey(t.Context(), runeKey('k'))
			if w.stopAsk.Load() {
				t.Fatal("intervening key kept Stop armed")
			}
			attentionPress(&a, key)
			key.At = key.At.Add(time.Second)
			if !attentionPress(&a, key) || w.stopAsk.Load() || strings.Contains(quitOutput(w), "nothing was stopped") {
				t.Fatal("second press did not confirm")
			}
		}
	}
}

func TestConsoleAttentionEvidence(t *testing.T) {
	w := typingWorkspace(t)
	defer w.Close()
	p := w.state.Marshal
	task := &p.run.Tasks[0]
	task.BaseCommit, task.ResultCommit = "base", "result"
	req := permission.Request{Kind: "marshal-command", RunID: p.RunID, Object: "/marshal accept " + task.PlanTaskID, ApprovalBinding: app.TaskCommandDigest(*task)}
	w.permissions.inbox = []permission.Request{req}
	w.state.KnownSecrets = []string{"private-diff-value"}
	h := marshal.HandIn{BaseCommit: "base", ResultCommit: "result", Diff: "diff --git a/one b/one\n+private-diff-value\ndiff --git a/two b/two\n+second\n"}
	a := consoleAttention{w: w, evidence: w.attentionFiles(permissionCardKey(req), h)}
	v := console.ThreadView{Cols: 120, Rows: 32, Plain: true, Light: true}
	draw := func() string { return strings.Join(a.render(v, true), "\n") }
	if s := draw(); !strings.Contains(s, "d open diff") {
		t.Fatal(s)
	}
	attentionPress(&a, runeKey('d'))
	if s := draw(); !strings.Contains(s, "1 of 2") || strings.Contains(s, "private-diff-value") {
		t.Fatal(s)
	}
	attentionPress(&a, runeKey(']'))
	if s := draw(); !strings.Contains(s, "+ second") {
		t.Fatal(s)
	}
	task.ResultCommit = "replacement"
	if s := draw(); strings.Contains(s, "d open diff") || strings.Contains(s, "+ second") {
		t.Fatal("old evidence followed a new tree")
	}
}

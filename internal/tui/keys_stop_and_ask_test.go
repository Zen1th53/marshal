//go:build linux

package tui

import (
	"context"
	"slices"
	"testing"
	"time"

	"github.com/Zen1th53/marshal/internal/app/control"
	"github.com/Zen1th53/marshal/internal/marshal"
	"github.com/Zen1th53/marshal/internal/permission"
)

// One y on a finished hand-in only asks.
func TestHomeYesAsksBeforeAManualStep(t *testing.T) {
	w := pausedWorkspace(t, "codex", marshal.Pause{})
	_, run := manualIdleFlow(w, marshal.HandedIn)
	w.setMarshalPanel(newMarshalPanel("R-1", "codex", run, ""))
	w.homeBoard = true
	w.endOpening()
	w.frameLinesFull(120, 40)
	p := homePrimaryOf(w.boardV2(), w.homeIn())
	if p.kind != "manual" {
		t.Fatalf("the fixture offers %q (%s), not a Manual step", p.kind, p.label)
	}
	before := w.GetUIState().LastCommand
	w.homeYesKey(t.Context(), KeyEvent{Type: KeyRune, Rune: 'y', At: time.Now()})
	if ask := w.typing.ask; ask == nil || ask.label != p.label || w.GetUIState().LastCommand != before {
		t.Fatalf("y alone did %q, asked %+v", w.GetUIState().LastCommand, ask)
	}
}

// y on the Board's delivery card asks too; Enter on the card delivers.
func TestDeliveryCardYesAsks(t *testing.T) {
	w := emptyBoardWorkspace(t)
	t.Cleanup(w.Close)
	t.Cleanup(func() { v2Cards.Delete(w) })
	delivery := permission.Request{Kind: permission.OwnerDeliveryKind, Object: "main", OwnerConfirmation: true, RunID: "RUN-deliver", Scope: "1 file changed", Reason: "Reviewed", Detail: "c0ffee"}
	run := marshal.Run{State: marshal.Verifying, PlanID: "PLAN-1", PlanVersion: 1, Settings: marshal.DefaultSettings(), Tasks: []marshal.Task{{PlanTaskID: "a", State: marshal.Merged}}}
	run.Settings.WorkMode = marshal.WorkModeAuto
	w.permissions.inbox = []permission.Request{delivery}
	w.deliveryStatus = func(string) (permission.Request, bool) { return delivery, false }
	w.setMarshalPanel(newMarshalPanel(delivery.RunID, "codex", run, ""))
	d, ok := w.v2HomeDecisionNow(time.Now())
	if !ok || d.kind != decisionDelivery {
		t.Fatalf("the fixture offers %q", d.kind)
	}
	before := w.GetUIState().LastCommand
	w.answerCardKey(KeyEvent{Type: KeyRune, Rune: 'y', At: time.Now()}, w.decisionRevision(d))
	if ask := w.typing.ask; ask == nil || ask.label != "deliver to main" || w.GetUIState().LastCommand != before {
		t.Fatalf("y alone did %q, asked %+v", w.GetUIState().LastCommand, ask)
	}
}

// Esc in TYPE stops the running answer although the chat has not got the keys, as
// after a reopened window. The next Esc leaves the input.
func TestConsoleEscStopsWhereverTypeIsShown(t *testing.T) {
	stop := true
	facts := control.SessionFacts{Provider: "claude", CLIVersion: "9.8.7", Turn: &control.TurnFacts{ID: "t1", State: "running"},
		Can: control.Abilities{Stop: &stop}}
	w, h, _ := offeredComposer(t, facts)
	w.homeBoard = true
	w.endOpening()
	w.focusNativeChat(false)
	w.attachConsole("owner")
	w.renderFullView()
	if !w.consoleInputFree() || w.homeConsoleStatus() == nil {
		t.Fatal("the Console has no input")
	}
	w.handleTerminalKey(t.Context(), KeyEvent{Type: KeyEsc})
	chatWaitFor(t, "the stop", func() bool {
		return slices.Contains(h.operations(), control.SessionOperation(control.StopTurn{Turn: "t1"}))
	})
	c := w.palette.consoleStatus
	if c.focus.keys {
		t.Fatal("the Esc that stopped the answer also left the input")
	}
	w.handleTerminalKey(t.Context(), KeyEvent{Type: KeyEsc})
	if !c.focus.keys {
		t.Fatal("the second Esc did not leave the input")
	}
}

// A chat that is replaced gives its words and the keyboard to the next one, with
// what was typed in between.
func TestTypingSurvivesAReplacedChat(t *testing.T) {
	w, runtime, _ := boardWithNativeChat(t)
	w.focusNativeChat(true)
	w.chat.mu.Lock()
	w.chat.view.SetDraft("half a ", 7)
	w.chat.mu.Unlock()
	if err := w.stopChatForRestart("")(context.Background()); err != nil {
		t.Fatal(err)
	}
	if got := w.composer.Text(); got != "half a " || !w.composing() {
		t.Fatalf("the line has %q", got)
	}
	w.composer.SetText("half a sentence")
	w.attachNativeChat(newFakeChatTransport(), runtime.ProjectRoot(), nil, nil, nil, nil, "", false)
	if text, caret, focused := w.composerDraft(); text != "half a sentence" || caret != 15 || !focused || w.composing() {
		t.Fatalf("the new chat has %q at %d, focused %v, line %q", text, caret, focused, w.composer.Text())
	}
}

// Ctrl+K, Continue acts on the card that the Console shows.
func TestConsoleBindsContinueToWhatItShows(t *testing.T) {
	w := pausedWorkspace(t, "codex", marshal.Pause{Reason: "codex stopped answering.", Code: marshal.CodeInfraRetry, Action: marshal.PauseRetryTask, TaskID: "T03"})
	w.homeBoard = true
	w.endOpening()
	w.attachConsole("owner")
	w.frameLinesFull(120, 40)
	z, ok := w.v2PauseNow(time.Now())
	if !ok || w.mountedConsole() == nil || w.boardUI.shownContinue.pause != z.enter.binding {
		t.Fatalf("bound to %q, the card is %q (%v)", w.boardUI.shownContinue.pause, z.enter.binding, ok)
	}
}

// Beside a chat that has the keys, Ctrl+K, Continue acts on the card in view too,
// and the keys on that card do nothing until the Board has them.
func TestBoardBindsContinueWhileTheChatHasTheKeys(t *testing.T) {
	w := pausedWorkspace(t, "codex", marshal.Pause{Reason: "codex stopped answering.", Code: marshal.CodeInfraRetry, Action: marshal.PauseRetryTask, TaskID: "T03"})
	w.homeBoard = true
	w.endOpening()
	w.attachNativeChat(newFakeChatTransport(), t.TempDir(), nil, nil, nil, nil, "", false)
	t.Cleanup(w.stopNativeChat)
	for _, chat := range []bool{false, true} {
		w.focusNativeChat(chat)
		w.frameLinesFull(140, 40)
		z, ok := w.v2PauseNow(time.Now())
		if !ok || w.mountedConsole() != nil || w.boardUI.shownContinue.pause != z.enter.binding {
			t.Fatalf("chat has the keys %v: bound to %q, the card is %q (%v)", chat, w.boardUI.shownContinue.pause, z.enter.binding, ok)
		}
		if keys := w.boardUI.homePauseRev != ""; keys == chat {
			t.Fatalf("chat has the keys %v: the card's keys are bound: %v", chat, keys)
		}
	}
}

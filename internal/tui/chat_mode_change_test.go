//go:build linux

package tui

import (
	"context"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/Zen1th53/marshal/internal/app"
	"github.com/Zen1th53/marshal/internal/chattransport"
)

// replaceChat closes the chat of the old work mode and opens the next one, as
// the change of the mode does while it is being saved.
func replaceChat(t *testing.T, w *Workspace) *fakeChatTransport {
	t.Helper()
	next := newFakeChatTransport()
	w.attachNativeChat(next, w.providerRoot(), nil, nil, nil, nil, "", false, "codex")
	return next
}

func turnsWith(tr *fakeChatTransport, text string) (count int) {
	for _, sent := range tr.sentTurns() {
		if strings.Contains(sent, text) {
			count++
		}
	}
	return count
}

// The owner answers a question while the work mode is being changed. The chat
// that asked is gone afterwards; the new one is told the question and the
// answer, once.
func TestAnswerDuringAModeChangeReachesTheNewChatOnce(t *testing.T) {
	old := newFakeChatTransport()
	w, _ := durableChat(t, old)
	if err := w.deliverNativeChatTurn(t.Context(), "earlier"); err != nil {
		t.Fatal(err)
	}
	w.openAsk(portableAskProposal(t, "Which way?", `[{"key":"enter","label":"the short way"},{"key":"s","label":"stop"}]`))
	saved := w.chatBinding.beginModeWrite()
	w.answerAsk(0)
	chatWaitFor(t, "the answer to wait", func() bool {
		card := w.currentAsk()
		return card != nil && card.answerPending()
	})
	time.Sleep(3 * sayPoll) // the answer has been looked at while it had to wait
	next := replaceChat(t, w)
	if got := next.sentTurns(); len(got) != 0 {
		t.Fatalf("sent while the mode was being saved: %q", got)
	}
	saved()

	const told = `Before the work mode changed, the owner was asked "Which way?" and answered "the short way".`
	chatWaitFor(t, "the answer in the new chat", func() bool { return turnsWith(next, told) == 1 })
	chatWaitFor(t, "the question to close", func() bool { return w.currentAsk() == nil })
	// What comes next shows that nothing else was waiting.
	endTurn(w, next)
	chatWaitFor(t, "the end of the turn", func() bool { return !w.marshalAnswering(w.chatNow()) })
	w.sayToMarshal(t.Context(), "go on")
	chatWaitFor(t, "the next message", func() bool { return turnsWith(next, "go on") == 1 })
	if turnsWith(next, "the short way") != 1 || turnsWith(old, "the short way") != 0 {
		t.Errorf("the new chat got %q, the old one %q", next.sentTurns(), old.sentTurns())
	}
}

// The change of the work mode ends right after the answer was turned away and
// before the waiting answer looks for the first time. The new chat still gets it.
func TestAnswerInTheLastMomentOfAModeChangeReachesTheNewChat(t *testing.T) {
	old := newFakeChatTransport()
	w, _ := durableChat(t, old)
	if err := w.deliverNativeChatTurn(t.Context(), "earlier"); err != nil {
		t.Fatal(err)
	}
	w.openAsk(portableAskProposal(t, "Which way?", `[{"key":"enter","label":"the short way"},{"key":"s","label":"stop"}]`))
	saved := w.chatBinding.beginModeWrite()
	var next *fakeChatTransport
	ledger := w.askLedger()
	ledger.mu.Lock()
	ledger.deliverHook = func(context.Context, askRecord, string) error {
		ledger.mu.Lock()
		ledger.deliverHook = nil
		ledger.mu.Unlock()
		next = replaceChat(t, w)
		saved()
		return chattransport.ErrTurnBusy
	}
	ledger.mu.Unlock()
	w.answerAsk(0)
	if next == nil {
		t.Fatal("the answer was not tried")
	}

	const told = `Before the work mode changed, the owner was asked "Which way?" and answered "the short way".`
	chatWaitFor(t, "the answer in the new chat", func() bool { return turnsWith(next, told) == 1 })
	chatWaitFor(t, "the question to close", func() bool { return w.currentAsk() == nil })
	if turnsWith(next, "the short way") != 1 || turnsWith(old, "the short way") != 0 {
		t.Errorf("the new chat got %q, the old one %q", next.sentTurns(), old.sentTurns())
	}
}

// A notice waits for the end of a turn, and that end comes in the middle of a
// change of the work mode. It goes to the new chat, once.
func TestHeldNoticeDuringAModeChangeGoesToTheNewChat(t *testing.T) {
	old := newFakeChatTransport()
	w, _ := durableChat(t, old)
	if err := w.deliverNativeChatTurn(t.Context(), "earlier"); err != nil {
		t.Fatal(err)
	}
	notice := chattransport.NewTurn("The architecture was accepted.")
	if !w.holdNativeNotice(t.Context(), notice, t.Context()) {
		t.Fatal("the notice does not wait for the turn")
	}
	saved := w.chatBinding.beginModeWrite()
	endTurn(w, old)
	chatWaitFor(t, "the notice to leave the queue", func() bool {
		w.chat.mu.Lock()
		defer w.chat.mu.Unlock()
		return len(w.chat.held) == 0
	})
	next := replaceChat(t, w)
	if turnsWith(old, notice.Text)+turnsWith(next, notice.Text) != 0 {
		t.Fatal("the notice was sent while the mode was being saved")
	}
	saved()
	chatWaitFor(t, "the notice in the new chat", func() bool { return turnsWith(next, notice.Text) == 1 })
	if slices.ContainsFunc(old.sentTurns(), func(s string) bool { return strings.Contains(s, notice.Text) }) {
		t.Errorf("the old chat got it too: %q", old.sentTurns())
	}
}

// The mode that is in force is chosen once more while the Marshal answers. The
// answer goes on in the same chat.
func TestChoosingTheSameModeAgainCutsNothingOff(t *testing.T) {
	provider := newFakeChatTransport()
	standInProvider(t, func(string) (chattransport.Transport, error) { return provider, nil })
	w, rt := realControlWorkspace(t, "SESSION-same-mode", false)
	w.screen = NewScreen(nil)
	host, err := app.NewExecutionHost(rt)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = host.Shutdown(context.Background()) })
	w.AttachExecutionHost(host)
	view, _, err := host.LaunchNativeChat(t.Context(), app.HostChatLaunch{WorkMode: "auto",
		HostLaunch: app.HostLaunch{Provider: "claude", Binary: "/provider", Args: marshalChatArgs(t, w, "claude")}})
	if err != nil {
		t.Fatal(err)
	}
	w.attachNativeChat(view, w.providerRoot(), nil, nil, nil, nil, "", false, "claude")
	t.Cleanup(w.stopNativeChat)
	if err := view.Send(t.Context(), chattransport.Turn{ID: "slow", Text: "a long question", Owner: true}); err != nil {
		t.Fatal(err)
	}
	chatWaitFor(t, "the question to arrive", func() bool { return turnsWith(provider, "a long question") == 1 })

	w.workModeChanged("auto")
	chatWaitFor(t, "the choice to be taken", func() bool { return !w.chatBinding.modeChanging() })
	if w.chatNow() != chattransport.Transport(view) || host.NativeTransport().ChatWorkMode() != "auto" || view.Conversation().State().Turn != "slow" {
		t.Errorf("the answer was cut off: %+v", view.Conversation().State())
	}
	w.mu.RLock()
	said := w.state.LastOutput
	w.mu.RUnlock()
	if strings.Contains(said, "cut off") {
		t.Errorf("Activity says %q", said)
	}
}

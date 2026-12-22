package tui

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/Zen1th53/marshal/internal/permission"
)

// The focus view switches to a card that was not the one focused; its keys
// are bound to the card drawn, while a card changing in place still refuses.
func TestDecisionFocusRebindsToTheNewCardAtRender(t *testing.T) {
	w := emptyBoardWorkspace(t)
	defer w.Close()
	defer v2Cards.Delete(w)
	dvInbox(w, "proxy.golang.org")
	w.runBoardAction(t.Context(), "home.decide")
	if w.boardUI.decisionFocus != focusDecision {
		t.Fatal("Decide did not focus the decision")
	}
	// A different card takes the place of the focused one.
	w.permissions.mu.Lock()
	w.permissions.inbox = []permission.Request{{Kind: "network", Object: "example.org", Reason: "x", RunID: "R-2", TaskID: "T04"}}
	w.permissions.mu.Unlock()
	d, ok := w.v2DecisionNow(time.Now())
	if !ok || d.key == w.boardUI.decisionKey {
		t.Fatalf("the card did not change: %+v", d)
	}
	// Without a render the old binding refuses the key, protecting the owner.
	// With the new card drawn the key acts on it.
	w.paintHome(boardVisual{theme: NewTheme(ThemeNoColor, true, true), now: time.Now()}, 120, 40)
	if w.boardUI.decisionRev != w.decisionRevision(d) {
		t.Fatalf("focus rev %q, card %q", w.boardUI.decisionRev, w.decisionRevision(d))
	}
	if !dvKey(w, 'y') || !strings.Contains(dvOutput(w), errNoRuntime.Error()) {
		t.Fatalf("allow without runtime: %q", dvOutput(w))
	}
	if item, ok := w.inboxView.Current(); !ok || item.Request != d.request {
		t.Fatalf("bound request %+v", item)
	}
	if strings.Contains(dvOutput(w), "The Board changed") {
		t.Fatalf("answer %q", dvOutput(w))
	}
}

// After the owner answers the trust prompt in the chat, the waiting line
// leaves the footer. The line reads "<provider> asks whether you trust this
// folder" since v0.9.8 (chatTrustWords).
func TestTrustWaitingLineClearsWhenPromptIsGone(t *testing.T) {
	w := emptyBoardWorkspace(t)
	defer w.Close()
	oldPoll, oldSettle := sayPoll, saySettle
	sayPoll, saySettle = 20*time.Millisecond, 20*time.Millisecond
	defer func() { sayPoll, saySettle = oldPoll, oldSettle }()
	var frame = "Do you trust the contents of this project?\n\n❯ Yes, I trust the contents of this project\n  No, exit\n"
	var mu = make(chan struct{}, 1)
	mu <- struct{}{}
	run := func(_ context.Context, args ...string) ([]byte, error) {
		<-mu
		defer func() { mu <- struct{}{} }()
		switch args[0] {
		case "display-message":
			return []byte("%7 0 0\n"), nil
		case "capture-pane":
			return []byte(frame), nil
		}
		return nil, nil
	}
	w.chatRun = run
	w.tmuxMu.Lock()
	w.tmuxActiveWins["marshal-chat"] = &activeTmuxAgent{id: "marshal-chat", role: "marshal-chat", paneID: "%7", window: "marshal-chat-fake", provider: "claude"}
	w.tmuxMu.Unlock()
	w.sayToMarshal(context.Background(), "hello")
	stWait(t, func() bool {
		return strings.Contains(stOutput(w), "asks whether you trust this folder")
	}, func() string { return stOutput(w) })
	<-mu
	frame = "Welcome\n\n> \n"
	mu <- struct{}{}
	stWait(t, func() bool {
		return !strings.Contains(stOutput(w), "asks whether you trust this folder")
	}, func() string { return stOutput(w) })
}

func stOutput(w *Workspace) string {
	w.mu.RLock()
	defer w.mu.RUnlock()
	return w.state.LastOutput
}

func stWait(t *testing.T, ok func() bool, why func() string) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for !ok() {
		if time.Now().After(deadline) {
			t.Fatalf("timed out: %s", why())
		}
		time.Sleep(10 * time.Millisecond)
	}
}

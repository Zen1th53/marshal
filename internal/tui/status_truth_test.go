package tui

import (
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

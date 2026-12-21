//go:build linux

package tui

import (
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"
)

// The architecture card directs acceptance to the browser and offers a
// private copy action even on a headless terminal.
func TestArchitectureCardOffersBrowserReviewAndShowsTheLink(t *testing.T) {
	displaySeams(t, "darwin", nil)
	w := architectureWorkspace(t)
	waitCards(t, w, "the sketch", sketched)
	withShownArchitecture(t, w)
	if _, err := w.webBoardServer(); err != nil {
		t.Fatal(err)
	}
	d := cardsFrame(w).Decision
	if d == nil {
		t.Fatalf("a desktop card hides the link: %+v", d)
	}
	assertArchitectureBoardTarget(t, d.Link, fixtureArchitectureLink)
	actions := []string{"o open in browser"}
	if editionExtreme {
		actions = []string{"o open Architecture in the Web Board"}
	}
	if got := keyNames(d.Actions); !slices.Equal(got, actions) {
		t.Fatalf("actions %q", got)
	}
	lines := strings.Join(decisionPaneLinesFor(*d, false, archReviewState{}), "\n")
	if strings.Contains(lines, d.Link) {
		t.Fatal("review credential reached the terminal")
	}
	for _, want := range []string{"Review link: /marshal web copy", architectureWebBoardLine} {
		if !strings.Contains(lines, want) {
			t.Fatalf("pane misses %q:\n%s", want, lines)
		}
	}
}

func TestArchitectureCardEnterTwiceLeavesReviewPending(t *testing.T) {
	displaySeams(t, "darwin", nil)
	w := architectureWorkspace(t)
	waitCards(t, w, "the sketch", sketched)
	withShownArchitecture(t, w)
	w.runBoardAction(t.Context(), "home.decide")
	if w.boardUI.decisionFocus != focusDecision {
		t.Fatal("Decide did not focus the architecture card")
	}
	at := time.Now()
	for _, when := range []time.Time{at, at.Add(2 * confirmPause)} {
		ev := KeyEvent{Type: KeyEnter, At: when}
		w.countKey(ev)
		w.handleBoardKey(ev)
		if w.v2PlanArmed() != "" || !strings.Contains(dvOutput(w), "No project is open") {
			t.Fatalf("Enter armed %q, answer %q", w.v2PlanArmed(), dvOutput(w))
		}
	}
}

// Trial: while the Marshal chat asked a question, the Inbox listed the
// architecture but its card was hidden, so o on that row led to "That card
// is gone". The row and the card agree: the architecture the owner chose
// on its Inbox row is its card, chat question or not.
func TestArchitectureRowWhileTheChatAsksOpensItsCard(t *testing.T) {
	displaySeams(t, "darwin", nil)
	w := architectureWorkspace(t)
	waitCards(t, w, "the sketch", sketched)
	const pane = "%9771"
	w.tmuxMu.Lock()
	if w.tmuxActiveWins == nil {
		w.tmuxActiveWins = map[string]*activeTmuxAgent{}
	}
	w.tmuxActiveWins["marshal-chat"] = &activeTmuxAgent{role: "marshal-chat", paneID: pane}
	w.tmuxMu.Unlock()
	noteChatAsked(pane, true)
	t.Cleanup(func() { noteChatAsked(pane, false) })
	if b := w.boardV2(); b.Decision != nil && b.Decision.Kind == decisionArchitecture {
		t.Fatal("the chat's question did not come first")
	}
	w.runBoardAction(t.Context(), "home.inbox")
	if w.boardUI.homePage != homePageInbox {
		t.Fatal("Inbox action did not open the Inbox")
	}
	b := w.boardV2()
	row := -1
	for i, ref := range b.Inbox.Refs {
		if strings.HasPrefix(ref, v2RefGate) {
			row = i
		}
	}
	if row < 0 {
		t.Fatalf("the Inbox does not list the architecture: %q", b.Inbox.Lines)
	}
	w.boardUI.homePageState.sel = fmt.Sprintf("inbox:%d:%s", row, b.Inbox.Lines[row])
	w.runBoardAction(t.Context(), "home.decide")
	if w.boardUI.decisionFocus != focusDecision {
		t.Fatalf("Decide on the architecture row did not open its card: %q", dvOutput(w))
	}
	// Home's own From-you keeps the chat's question first (0.9.14: "an open
	// question ... and only then the architecture"); the focused pane draws
	// the card the owner chose (paintHome takes focusedDecisionNow).
	if d, ok := w.focusedDecisionNow(time.Now()); !ok || d.kind != decisionArchitecture {
		t.Fatalf("the focused card is %q (%v), not the architecture", d.kind, ok)
	}
	v := boardVisual{theme: NewTheme(ThemeNoColor, true, true), now: time.Now()}
	if lines := strings.Join(w.paintHome(v, 100, 30), "\n"); strings.Contains(lines, "That card is") || w.boardUI.decisionFocus == "" {
		t.Fatalf("the chosen card went away:\n%s", lines)
	}
}

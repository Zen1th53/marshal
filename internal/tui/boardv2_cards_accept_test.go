//go:build linux

package tui

import (
	"context"
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/Zen1th53/marshal/internal/app"
)

// The architecture card directs acceptance to the browser and shows the
// review link as text, display or not: in tmux or over SSH the clipboard
// may drop it.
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
	actions := []string{"a open in browser", "c copy link", "k comment"}
	instruction := "Open the review in your browser to accept the architecture."
	if editionExtreme {
		actions = []string{"a open Architecture in the Web Board", "c copy Board link"}
		instruction = autoArchitectureReviewLine
	}
	if got := keyNames(d.Actions); !slices.Equal(got, actions) {
		t.Fatalf("actions %q", got)
	}
	lines := strings.Join(decisionPaneLinesFor(*d, false, archReviewState{}), "\n")
	for _, want := range []string{"Review link: " + d.Link, instruction} {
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
	orig := architectureSessionAccept
	t.Cleanup(func() { architectureSessionAccept = orig })
	architectureSessionAccept = func(context.Context, *app.ArchitectureReviewSession, *app.ArchitectureView) (json.RawMessage, error) {
		t.Error("terminal Enter reached the acceptance handler")
		return nil, nil
	}
	if !dvKey(w, 'o') || w.boardUI.decisionFocus != focusDecision {
		t.Fatal("o did not focus the architecture card")
	}
	instruction := "in the browser"
	if editionExtreme {
		instruction = autoArchitectureReviewLine
	}
	at := time.Now()
	for _, when := range []time.Time{at, at.Add(2 * confirmPause)} {
		ev := KeyEvent{Type: KeyEnter, At: when}
		w.countKey(ev)
		w.handleBoardKey(ev)
		if w.v2PlanArmed() != "" || !strings.Contains(dvOutput(w), instruction) {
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
	if !dvKey(w, 'i') || w.boardUI.homePage != homePageInbox {
		t.Fatal("i did not open the Inbox")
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
	if !dvKey(w, 'o') || w.boardUI.decisionFocus != focusDecision {
		t.Fatalf("o on the architecture row did not open its card: %q", dvOutput(w))
	}
	if d := cardsFrame(w).Decision; d == nil || d.Kind != decisionArchitecture {
		t.Fatalf("the card is %+v, not the architecture", d)
	}
	v := boardVisual{theme: NewTheme(ThemeNoColor, true, true), now: time.Now()}
	if lines := strings.Join(w.paintHome(v, 100, 30), "\n"); strings.Contains(lines, "That card is") || w.boardUI.decisionFocus == "" {
		t.Fatalf("the chosen card went away:\n%s", lines)
	}
}

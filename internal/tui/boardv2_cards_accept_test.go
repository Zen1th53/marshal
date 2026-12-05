//go:build linux

package tui

import (
	"context"
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/Zen1th53/marshal/internal/app"
)

// The architecture card offers the Accept here, and always shows the
// review link as text, display or not: in tmux or over SSH the clipboard
// may drop it.
func TestArchitectureCardOffersAcceptAndShowsTheLink(t *testing.T) {
	displaySeams(t, "darwin", nil)
	w := architectureWorkspace(t)
	waitCards(t, w, "the sketch", sketched)
	withArchitectureLink(w)
	d := cardsFrame(w).Decision
	if d == nil || d.Link != fixtureArchitectureLink {
		t.Fatalf("a desktop card hides the link: %+v", d)
	}
	if got := keyNames(d.Actions); !slices.Equal(got, []string{"⏎ accept here (press twice)", "a open in browser", "c copy link", "k comment"}) {
		t.Fatalf("actions %q", got)
	}
	lines := strings.Join(decisionPaneLines(*d, false), "\n")
	for _, want := range []string{"Review link: " + fixtureArchitectureLink, "Enter twice accepts it here"} {
		if !strings.Contains(lines, want) {
			t.Fatalf("pane misses %q:\n%s", want, lines)
		}
	}
}

// Enter twice on the architecture card runs the review's own Accept; one
// Enter only arms it and another key cancels.
func TestArchitectureCardEnterTwiceAccepts(t *testing.T) {
	displaySeams(t, "darwin", nil)
	w := architectureWorkspace(t)
	waitCards(t, w, "the sketch", sketched)
	withArchitectureLink(w)
	m := w.marshalSession()
	m.mu.Lock()
	m.architecture.SourceContractDigest = walkContract().Digest
	m.mu.Unlock()
	var accepted atomic.Int32
	orig := architectureSessionAccept
	t.Cleanup(func() { architectureSessionAccept = orig })
	architectureSessionAccept = func(_ context.Context, s *app.ArchitectureReviewSession, _ *app.ArchitectureView) (json.RawMessage, error) {
		if s.URL != fixtureArchitectureLink {
			t.Errorf("accepted another review: %s", s.URL)
		}
		accepted.Add(1)
		return nil, nil
	}
	enter := func() bool { return w.handleBoardKey(KeyEvent{Type: KeyEnter}) }

	if !dvKey(w, 'o') || w.boardUI.decisionFocus != focusDecision {
		t.Fatal("o did not focus the architecture card")
	}
	if !enter() || accepted.Load() != 0 || !strings.Contains(dvOutput(w), "Press Enter again") {
		t.Fatalf("one Enter accepted or did not arm: %d %q", accepted.Load(), dvOutput(w))
	}
	dvKey(w, 'x')
	if !strings.Contains(dvOutput(w), "Not accepted") || w.v2PlanArmed() != "" {
		t.Fatalf("another key did not cancel: %q", dvOutput(w))
	}
	enter()
	enter()
	deadline := time.Now().Add(5 * time.Second)
	for accepted.Load() == 0 && time.Now().Before(deadline) {
		time.Sleep(10 * time.Millisecond)
	}
	if accepted.Load() != 1 {
		t.Fatalf("Enter twice ran the Accept %d times", accepted.Load())
	}
	for !strings.Contains(dvOutput(w), "Architecture accepted") && time.Now().Before(deadline) {
		time.Sleep(10 * time.Millisecond)
	}
	if !strings.Contains(dvOutput(w), "Architecture accepted") {
		t.Fatalf("answer %q", dvOutput(w))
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

package tui

import (
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/Zen1th53/marshal/internal/board/vm"
)

// Trial: Home said "o decides here", but o with no card typed "o" into the
// say line ("to the Marshal › o"). Home now explains how to open actions.
func TestOWithNoCardNeverTypesIntoTheSayLine(t *testing.T) {
	w := emptyBoardWorkspace(t)
	defer w.Close()
	defer v2Cards.Delete(w)
	if !dvKey(w, 'o') {
		t.Fatal("o went on to the composer")
	}
	if w.composing() || w.composer.Text() != "" {
		t.Fatalf("o opened the say line: %q", w.composer.Text())
	}
	if w.boardUI.decisionFocus != "" {
		t.Fatal("o focused a card that is not there")
	}
	if !strings.Contains(dvOutput(w), "o does nothing here. s writes to the Marshal; Ctrl+K opens actions.") {
		t.Fatalf("answer %q", dvOutput(w))
	}
}

// The From-you line promises "o decides here" only while a card is there to
// decide; a wait with no card (no worker started) does not send the owner
// to a key that opens nothing.
func TestFromYouPromisesODecidesOnlyWithACard(t *testing.T) {
	b := homeRunning()
	b.NowLine.FromYou, b.NowLine.FromYouOK = "no worker on the queued tasks for 5m: open the Marshal chat", false
	if got, _ := homeFromYou(b, homePrimaryOf(b, homeIn{})); strings.Contains(got, "^K decide opens it here") {
		t.Fatalf("no card, but the line says o decides: %q", got)
	}
	b.Decision = &vm.Decision{Kind: decisionInbox}
	if got, _ := homeFromYou(b, homePrimaryOf(b, homeIn{})); !strings.Contains(got, "^K decide opens it here") {
		t.Fatalf("a card, but the line does not name o: %q", got)
	}
}

// Trial: in the Inbox with the second item selected, o opened the first
// card instead. Decide focuses the card of the selected row.
func TestOOnAnInboxRowFocusesThatDecision(t *testing.T) {
	w := emptyBoardWorkspace(t)
	defer w.Close()
	defer v2Cards.Delete(w)
	dvInbox(w, "proxy.golang.org", "example.com")
	items := w.boardInbox()
	if len(items) != 2 {
		t.Fatalf("inbox has %d items", len(items))
	}
	// Since v0.9.4 ("One screen, few keys") Inbox and Decide are Ctrl+K
	// actions; bare i and o on Home are stray keys.
	w.runBoardAction(t.Context(), "home.inbox")
	if w.boardUI.homePage != homePageInbox {
		t.Fatal("the Inbox action did not open the Inbox")
	}
	b := w.boardV2()
	row := -1
	for i, ref := range b.Inbox.Refs {
		if ref == v2RefInbox+items[1].Request.Key() {
			row = i
		}
	}
	if row < 0 {
		t.Fatalf("no Inbox row for the second request: %q", b.Inbox.Refs)
	}
	w.boardUI.homePageState.sel = fmt.Sprintf("inbox:%d:%s", row, b.Inbox.Lines[row])
	w.runBoardAction(t.Context(), "home.decide")
	if w.boardUI.decisionFocus != focusDecision {
		t.Fatal("Decide did not focus a decision")
	}
	want := inboxDecision(items[1]).key
	if w.boardUI.decisionKey != want {
		t.Fatalf("o focused %q, want the selected row's %q", w.boardUI.decisionKey, want)
	}
	// The focused pane draws the chosen card (paintHome takes
	// focusedDecisionNow); Home's own From-you still leads with the first.
	if d, ok := w.focusedDecisionNow(time.Now()); !ok || !strings.Contains(d.card.Title, "example.com") {
		t.Fatalf("the card shows %+v, not the selected request", d.card)
	}
	v := boardVisual{theme: NewTheme(ThemeNoColor, true, true), now: time.Now()}
	if lines := strings.Join(w.paintHome(v, 100, 30), "\n"); !strings.Contains(lines, "example.com") || w.boardUI.decisionKey != want {
		t.Fatalf("the pane does not show the selected request:\n%s", lines)
	}
	// Its keys act on it. Since 0.9.2 ("One question at a time") an inbox
	// request is a From-you card: y (or Enter) allows the selected request,
	// here refused only because no runtime is attached.
	if !dvKey(w, 'y') || !strings.Contains(dvOutput(w), errNoRuntime.Error()) {
		t.Fatalf("y did not decide the selected request: %q", dvOutput(w))
	}
	if item, ok := w.inboxView.Current(); !ok || item.Request != items[1].Request {
		t.Fatalf("bound request %+v, want the selected %s", item.Request, items[1].Canonical)
	}
}

// Workstation: the Board stayed on "That card is gone; Esc goes back." once
// the focused card was settled elsewhere. It goes back to Home by itself.
func TestSettledCardReturnsToHome(t *testing.T) {
	w := emptyBoardWorkspace(t)
	defer w.Close()
	defer v2Cards.Delete(w)
	dvInbox(w, "proxy.golang.org")
	w.runBoardAction(t.Context(), "home.decide")
	if w.boardUI.decisionFocus != focusDecision {
		t.Fatal("Decide (Ctrl+K) did not focus the decision")
	}
	// The request is settled somewhere else (the Web Board, the Marshal).
	w.permissions.mu.Lock()
	w.permissions.inbox = nil
	w.permissions.mu.Unlock()
	v := boardVisual{theme: NewTheme(ThemeNoColor, true, true), now: time.Now()}
	lines := strings.Join(w.paintHome(v, 100, 30), "\n")
	if w.boardUI.decisionFocus != "" {
		t.Fatal("focus stayed on a settled card")
	}
	if strings.Contains(lines, "That card is gone") {
		t.Fatalf("the Board drew the empty card:\n%s", lines)
	}
	if !strings.Contains(dvOutput(w), cardGoneNote) {
		t.Fatalf("answer %q", dvOutput(w))
	}
}

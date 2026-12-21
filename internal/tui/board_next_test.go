//go:build linux

package tui

import (
	"context"
	"strings"
	"testing"

	"github.com/Zen1th53/marshal/internal/marshal"
	boardmodel "github.com/Zen1th53/marshal/internal/tui/board/model"
)

// closedPanel is a published panel whose run head has the given state and
// counts, as marshalPublish hands noteRunClosed.
func closedPanel(runID string, state marshal.RunState, done, total int) *MarshalPanel {
	head := boardmodel.RunHead{ID: runID, State: state, Done: done, Total: total}
	return &MarshalPanel{RunID: runID, State: state, Board: boardmodel.Board{Run: head}}
}

// A Verifying → Closed transition for a run shows the card once, built from
// the run head. A re-publish of the closed run, after the owner closes the
// card with n, does not re-open it.
func TestNextCardOnClose(t *testing.T) {
	// The classic inbox card; the v2 card is boardv2_cards_owner_test.go.
	w := emptyBoardWorkspace(t)
	prev := closedPanel("RUN-1", marshal.Verifying, 4, 4)
	cur := closedPanel("RUN-1", marshal.Closed, 4, 4)
	w.noteRunClosed(prev, cur)
	c := w.currentNext()
	if c == nil {
		t.Fatal("the card did not open on Verifying → Closed")
	}
	if c.RunID != "RUN-1" || c.Done != 4 || c.Total != 4 {
		t.Fatalf("card built wrong: %+v", c)
	}
	// The home's From you names the card and sends the owner to the web.
	if text := frameText(w, 120, 40); !strings.Contains(text, "What next? — ^K decide opens it here · w opens the web") {
		t.Fatalf("From you does not name the card:\n%s", text)
	}
	// The owner closes the card with n; a re-publish of the closed run does
	// not re-open it.
	w.clearNext()
	w.noteRunClosed(cur, cur)
	if w.currentNext() != nil {
		t.Fatal("the card re-opened on a re-published Closed run")
	}
}

// Starting the TUI with an already-closed latest run shows no card: the first
// publish of a closed run has no non-closed predecessor here.
func TestNextCardNotOnStartupClosedRun(t *testing.T) {
	w := emptyBoardWorkspace(t)
	cur := closedPanel("RUN-1", marshal.Closed, 2, 2)
	// No previous panel: the recovered run is published closed straight away.
	w.noteRunClosed(nil, cur)
	if w.currentNext() != nil {
		t.Fatal("a card opened for an already-closed startup run")
	}
	// A previous panel for a different run is not this run's predecessor.
	w.noteRunClosed(closedPanel("RUN-0", marshal.Verifying, 1, 1), cur)
	if w.currentNext() != nil {
		t.Fatal("a card opened although no non-closed predecessor of this run was published")
	}
}

// n focuses the Marshal chat (as m does) and closes the card; d opens the
// Web Board and leaves the card up.
func TestNextCardKeys(t *testing.T) {
	w, _, _ := boardWithNativeChat(t)
	displaySeams(t, "linux", nil)
	const link = "http://127.0.0.1:1/next-details"
	w.UseHostBoard(func(context.Context) (string, error) { return link, nil })
	w.openNext(boardmodel.RunHead{ID: "run", State: marshal.Closed, Done: 1, Total: 1})
	if w.currentNext() == nil {
		t.Fatal("the card did not open")
	}
	// d offers a private link on a headless terminal.
	if !w.handleV2CardKey(KeyEvent{Type: KeyRune, Rune: 'd'}) {
		t.Fatal("d was not taken by the card")
	}
	if w.verView.Load() || !strings.Contains(dvOutput(w), "/marshal web copy") || w.webBoard().copyLink != link {
		t.Fatalf("completion details did not go to the Web Board: %q", dvOutput(w))
	}
	if w.currentNext() == nil {
		t.Fatal("the card closed when d opened the view")
	}
	// n focuses the chat and closes the card.
	if !w.handleV2CardKey(KeyEvent{Type: KeyRune, Rune: 'n'}) {
		t.Fatal("n was not taken by the card")
	}
	if w.currentNext() != nil {
		t.Fatal("the card stayed open after n")
	}
	if !w.nativeChatFocused() {
		t.Fatal("n did not focus the Marshal chat")
	}
}

// The card states runtime counts, including any unfinished tasks.
func TestNextCardText(t *testing.T) {
	cases := []struct {
		name string
		card nextCard
		want string
	}{
		{"all done, no limit", nextCard{Done: 4, Total: 4}, "Done: 4 of 4 tasks verified and merged."},
		{"not all done", nextCard{Done: 3, Total: 4}, "Done: 3 of 4 tasks verified and merged. Not done: 1."},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := tc.card.line(); got != tc.want {
				t.Fatalf("line() = %q, want %q", got, tc.want)
			}
		})
	}
}

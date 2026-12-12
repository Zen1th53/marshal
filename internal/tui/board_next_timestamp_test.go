package tui

import (
	"testing"
	"time"

	boardmodel "github.com/Zen1th53/marshal/internal/tui/board/model"
)

func TestNextCardRecordsWhenItOpens(t *testing.T) {
	w := NewWorkspace(nil, "project", "session")
	defer w.Close()
	before := time.Now()
	w.openNext(boardmodel.RunHead{ID: "run"})
	card := w.currentNext()
	if card == nil || card.At.Before(before) || card.At.After(time.Now()) {
		t.Fatalf("post-run card has no current opening time: %+v", card)
	}
}

// newNextCard reads the counts off the run head. Marshal has no budget, so the
// line carries no budget sentence.
func TestNextCardFromHead(t *testing.T) {
	c := newNextCard(boardmodel.RunHead{ID: "R", Done: 3, Total: 4})
	if got := c.line(); got != "Done: 3 of 4 tasks verified and merged. Not done: 1." {
		t.Fatalf("line() = %q", got)
	}
}

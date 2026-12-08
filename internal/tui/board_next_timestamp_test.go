package tui

import (
	"testing"
	"time"

	"github.com/Zen1th53/marshal/internal/marshal"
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

// newNextCard reads the counts off the run head: Budget is the rounded
// percent of the token ceiling, shown only when the plan set one.
func TestNextCardFromHead(t *testing.T) {
	c := newNextCard(boardmodel.RunHead{ID: "R", Done: 3, Total: 4, TokenLimit: 1000, Tokens: marshal.Amount{Value: 380, Known: true}})
	if !c.HasBudget || c.Budget != 38 {
		t.Fatalf("budget from head wrong: %+v", c)
	}
	if got := c.line(); got != "Done: 3 of 4 tasks verified and merged. Not done: 1. Budget 38%." {
		t.Fatalf("line() = %q", got)
	}
	// Rounding: 375/1000 rounds to 38, not 37.
	if c := newNextCard(boardmodel.RunHead{TokenLimit: 1000, Tokens: marshal.Amount{Value: 375, Known: true}}); c.Budget != 38 {
		t.Fatalf("rounding wrong: %d", c.Budget)
	}
	// No ceiling: no budget.
	if c := newNextCard(boardmodel.RunHead{Done: 1, Total: 1}); c.HasBudget {
		t.Fatalf("budget shown with no ceiling: %+v", c)
	}
}

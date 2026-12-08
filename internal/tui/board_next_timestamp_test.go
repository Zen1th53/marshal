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

package tui

import (
	"time"

	"github.com/Zen1th53/marshal/internal/app/control"
	"github.com/Zen1th53/marshal/internal/board/vm"
	"github.com/Zen1th53/marshal/internal/chattransport"
)

// stoppedAnswerRecords is a question whose answer the owner stopped.
func stoppedAnswerRecords() []control.JournalRecord {
	at := time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)
	return []control.JournalRecord{
		{Seq: 1, At: at, Turn: "t1", State: "running", Text: "a long question"},
		{Seq: 2, At: at, Turn: "t1", Kind: string(chattransport.EventText), Message: "m1", Text: "half an ans"},
		{Seq: 3, At: at, Turn: "t1", State: "interrupted", CutBy: vm.CutByOwner},
	}
}

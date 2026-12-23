package app

import (
	"encoding/json"
	"path/filepath"
	"strings"
	"testing"

	ct "github.com/Zen1th53/marshal/internal/chattransport"
	"github.com/Zen1th53/marshal/internal/hostlog"
)

// What the agent tells the owner after a notice of Marshal is in the
// conversation, also when the host dies before the end. The notice itself and
// the agent's calls are in no record that a screen gets.
func TestAnswerToANoticeIsShownWithoutTheNotice(t *testing.T) {
	s := openTranscriptTest(t, transcriptJournal(t, filepath.Join(t.TempDir(), hostlog.FileName), 0))
	const words = "[Marshal] The run closed. Tell the person."
	notice := ct.Turn{ID: "n", Text: words}
	if _, err := s.RecordTurn(t.Context(), 1, notice, TranscriptRunning); err != nil {
		t.Fatal(err)
	}
	transcriptObserve(t, s, 1, ct.Event{TurnID: "n", Kind: ct.EventToolUse, ToolID: "1", ToolName: "Read"})
	if got := transcriptObserve(t, s, 1, ct.Event{TurnID: "n", Kind: ct.EventText, MessageID: "m", Text: "Delivered."}); len(got) != 2 {
		t.Fatalf("first words: %q", transcriptTold(got))
	}
	transcriptObserve(t, s, 1, ct.Event{TurnID: "n", Kind: ct.EventToolUse, ToolID: "2", ToolName: "Read"})
	if err := closeLostTurns(t.Context(), s.journal, "s"); err != nil {
		t.Fatal(err)
	}
	got := transcriptOf(t, s.journal)
	if len(got) != 3 || got[0].State != TranscriptRunning || got[1].Event.Text != "Delivered." || got[2].State != TranscriptInterrupted {
		t.Fatalf("displayed: %q", transcriptTold(got))
	}
	for _, r := range got {
		wire := journalRecord(r)
		if wire.FromMarshal != (r.State != "") {
			t.Errorf("whose turn: %+v", wire)
		}
		if raw, err := json.Marshal(wire); err != nil || strings.Contains(string(raw), "Tell the person") {
			t.Errorf("%s %v", raw, err)
		}
	}
}

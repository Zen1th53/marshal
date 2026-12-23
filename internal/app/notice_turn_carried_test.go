package app

import (
	"errors"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/Zen1th53/marshal/internal/app/control"
	ct "github.com/Zen1th53/marshal/internal/chattransport"
	"github.com/Zen1th53/marshal/internal/hostlog"
	"github.com/Zen1th53/marshal/internal/model"
)

// The answer to a notice of Marshal goes along to the next provider, still
// without the notice, and nobody can go back to it as to a message of his own.
func TestAnswerToANoticeGoesAlongAndIsNoPlaceToGoBackTo(t *testing.T) {
	journal := transcriptJournal(t, filepath.Join(t.TempDir(), hostlog.FileName), 0)
	s := openTranscriptTest(t, journal)
	say := func(turn ct.Turn, answer string) {
		t.Helper()
		if _, err := s.RecordTurn(t.Context(), 1, turn, TranscriptRunning); err != nil {
			t.Fatal(err)
		}
		transcriptObserve(t, s, 1, ct.Event{TurnID: turn.ID, Kind: ct.EventText, MessageID: "m-" + turn.ID, Text: answer})
		transcriptObserve(t, s, 1, ct.Event{TurnID: turn.ID, Kind: ct.EventResult})
	}
	say(ct.Turn{ID: "a", Text: "Build the export.", Owner: true}, "It is built.")
	say(ct.Turn{ID: "n", Text: "[Marshal] The run closed. Tell the person."}, "Delivered.")
	say(ct.Turn{ID: "b", Text: "Thank you.", Owner: true}, "You are welcome.")

	var records []hostlog.TranscriptRecord
	for cursor := (hostlog.TranscriptCursor{Session: "s"}); ; {
		page, err := journal.ReadTranscript(t.Context(), cursor, 100)
		if err != nil {
			t.Fatal(err)
		}
		records = append(records, page.Records...)
		if len(page.Records) == 0 || page.Next == cursor {
			break
		}
		cursor = page.Next
	}
	if _, _, err := cutBefore(records, control.Ref("n")); !errors.Is(err, model.ErrInvalid) || !strings.Contains(err.Error(), "Marshal itself asked the agent") {
		t.Errorf("back to a notice: %v", err)
	}
	if kept, _, err := cutBefore(records, control.Ref("b")); err != nil || len(kept) == 0 {
		t.Errorf("back to the owner's own message: %d, %v", len(kept), err)
	}

	next, err := OpenSessionTranscript(t.Context(), journal, "next", nil)
	if err != nil {
		t.Fatal(err)
	}
	carried, err := next.missing(records, time.Time{})
	if err != nil {
		t.Fatal(err)
	}
	if !slices.ContainsFunc(carried, func(p transcriptPayload) bool { return p.Turn == "n" && p.Notice }) ||
		!slices.ContainsFunc(carried, func(p transcriptPayload) bool { return p.Turn == "n" && p.Text == "Delivered." }) {
		t.Errorf("the answer did not go along: %+v", carried)
	}
	if slices.ContainsFunc(carried, func(p transcriptPayload) bool { return strings.Contains(p.Text, "Tell the person") }) {
		t.Error("the notice itself went along")
	}
}

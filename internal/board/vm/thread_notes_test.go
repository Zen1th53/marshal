package vm

import (
	"testing"

	ct "github.com/Zen1th53/marshal/internal/chattransport"
)

// An order that Marshal carried out can stand below a running answer. A note
// about a turn finds it although it has ended, and the report of a helper goes
// to the newest turn of the agent.
func TestThreadOwnTurnsAndLateNotes(t *testing.T) {
	note := func(seq uint64, turn, kind, words string) ThreadRecord {
		r := eventRecord(seq, ct.Event{Kind: ct.EventSession, TurnID: turn})
		r.Note, r.Detail = kind, words
		return r
	}
	own := ownerRecord(2, "order", ThreadRunning)
	own.Own = true
	got := ProjectThread([]ThreadRecord{
		ownerRecord(1, "a", ThreadRunning),
		own,
		eventRecord(3, ct.Event{Kind: ct.EventText, TurnID: "order", MessageID: "order", Text: "Merged."}),
		eventRecord(4, ct.Event{Kind: ct.EventResult, TurnID: "order"}),
		eventRecord(5, ct.Event{Kind: ct.EventText, TurnID: "a", MessageID: "m", Text: "Done."}),
		eventRecord(6, ct.Event{Kind: ct.EventResult, TurnID: "a"}),
		note(7, "a", NoteAdded, "You added: this"),
		note(8, "", NoteHelper, "A helper reports: that"),
	})
	if got.Resync || len(got.Turns) != 2 || got.Turns[0].State != ThreadComplete || got.Turns[1].State != ThreadComplete || len(got.Turns[1].Blocks) != 1 {
		t.Fatalf("%+v", got)
	}
	if b := got.Turns[0].Blocks; len(b) != 3 || b[1].Note != NoteAdded || b[2].Note != NoteHelper {
		t.Fatalf("%+v", b)
	}
}

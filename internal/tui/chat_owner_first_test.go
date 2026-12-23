package tui

import (
	"strings"
	"testing"

	"github.com/Zen1th53/marshal/internal/chattransport"
	"github.com/Zen1th53/marshal/internal/tui/board/widgets/chat"
)

// In a chat of the host the owner's message does not wait behind a notice while
// the Marshal answers; in any other case the oldest goes first.
func TestOwnersMessagePassesWaitingNotices(t *testing.T) {
	item := func(id int, owner bool) sayItem { return sayItem{id: id, turn: chattransport.Turn{Owner: owner}} }
	mixed := []sayItem{item(1, false), item(2, false), item(3, true), item(4, true)}
	for _, tc := range []struct {
		name         string
		pending      []sayItem
		hosted, busy bool
		want         int
	}{
		{"answering", mixed, true, true, 3},
		{"free", mixed, true, false, 1},
		{"a chat of this window", mixed, false, true, 1},
		{"only notices", mixed[:2], true, true, 1},
	} {
		if got := (&sayState{pending: tc.pending}).readyLocked(tc.hosted, tc.busy); got.id != tc.want {
			t.Errorf("%s: message %d goes first, want %d", tc.name, got.id, tc.want)
		}
	}
}

// The words for an answer that the owner stopped are the same in the drawn chat
// and carry no advice to send the message again.
func TestStoppedAnswerIsNamedInTheChat(t *testing.T) {
	entries, more := journalChatEntries(stoppedAnswerRecords())
	if len(entries) != 3 || len(more) != 1 {
		t.Fatalf("%d entries, %d more", len(entries), len(more))
	}
	note, answer := entries[2], entries[1]
	if note.Role != chat.Note || !strings.Contains(note.Text, "Stopped by you") || strings.Contains(note.Text, "again") {
		t.Errorf("the note is %q", note.Text)
	}
	if answer.Role != chat.Marshal || !answer.CutOff {
		t.Errorf("the answer is not marked as cut off: %+v", answer)
	}
}

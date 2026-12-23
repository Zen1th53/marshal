package console

import (
	"strings"
	"testing"
	"time"

	"github.com/Zen1th53/marshal/internal/board/vm"
	ct "github.com/Zen1th53/marshal/internal/chattransport"
)

// noticeThread has a turn that a notice of Marshal started between two of the owner's.
func noticeThread() vm.Thread {
	at := time.Date(2026, 5, 4, 9, 41, 0, 0, time.Local)
	text := func(id uint64, words string) []vm.ThreadBlock {
		return []vm.ThreadBlock{{ID: id, Kind: ct.EventText, Text: words, State: vm.ThreadComplete}}
	}
	return vm.Thread{Available: true, Turns: []vm.ThreadTurn{
		{ID: "a", Prompt: "Build the export.", TurnFigures: vm.TurnFigures{StartedAt: &at}, State: vm.ThreadComplete, Blocks: text(1, "The export is built.")},
		{ID: "n", FromMarshal: true, TurnFigures: vm.TurnFigures{StartedAt: &at}, State: vm.ThreadComplete, Blocks: text(2, "The delivery has finished.")},
		{ID: "b", Prompt: "Thank you.", TurnFigures: vm.TurnFigures{StartedAt: &at}, State: vm.ThreadComplete, Blocks: text(3, "You are welcome.")},
	}}
}

// What the agent says after a notice of Marshal has no message of the owner
// above it: no empty prompt, no clock of its own and no "You:" in a copy.
func TestTurnOfANoticeHasNoPromptAndNoClock(t *testing.T) {
	v := ThreadView{Cols: 60, Rows: 30, Plain: true}
	alone := noticeThread()
	alone.Turns = alone.Turns[1:2]
	if got := strings.TrimSpace(threadGrid(t, v, alone, ThreadScroll{})); !strings.Contains(got, "The delivery has finished.") || strings.Contains(got, "09:41") || strings.Contains(got, "\n") {
		t.Errorf("the turn alone is more than its answer:\n%s", got)
	}
	if got := threadGrid(t, v, noticeThread(), ThreadScroll{}); strings.Count(got, "09:41") != 2 {
		t.Errorf("want the time of the owner's two messages only:\n%s", got)
	}
	text, turns := v.Layout(noticeThread()).ConversationText()
	want := "You: Build the export.\n\nMarshal: The export is built.\n\nMarshal: The delivery has finished.\n\nYou: Thank you.\n\nMarshal: You are welcome."
	if text != want || turns != 3 {
		t.Errorf("copied %d turns:\n%s", turns, text)
	}
}

// The keys that go from message to message pass over such a turn.
func TestPreviousAndNextMessagePassOverANotice(t *testing.T) {
	l := ThreadView{Cols: 60, Rows: 4, Plain: true}.Layout(noticeThread())
	at := l.Prompt(ThreadScroll{}, -1)
	if at.turn != "b" {
		t.Fatalf("the newest message: %q", at.turn)
	}
	if at = l.Prompt(at, -1); at.turn != "a" {
		t.Fatalf("back from there: %q", at.turn)
	}
	if at = l.Prompt(at, 1); at.turn != "b" {
		t.Fatalf("forward again: %q", at.turn)
	}
	if at = l.Prompt(ThreadScroll{turn: "n", block: 2}, -1); at.turn != "a" {
		t.Fatalf("back from the notice's answer: %q", at.turn)
	}
}

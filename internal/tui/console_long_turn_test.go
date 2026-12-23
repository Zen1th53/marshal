//go:build linux

package tui

import (
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/Zen1th53/marshal/internal/app/control"
	"github.com/Zen1th53/marshal/internal/board/vm"
	"github.com/Zen1th53/marshal/internal/chattransport"
)

func followedLog(session string) (*consoleThreadLog, func(...control.JournalRecord)) {
	l := newConsoleThreadLog()
	l.session, l.hosted = session, true
	seq := uint64(0)
	return l, func(records ...control.JournalRecord) {
		for i := range records {
			seq++
			records[i].Seq = seq
		}
		l.follow(control.JournalPage{Records: records, Head: seq, Next: control.JournalCursor{HostEpoch: "one", Seq: seq}})
	}
}

// One turn that is longer than the log shows its beginning and what is newest,
// and the next turn follows it.
func TestTurnLongerThanTheLog(t *testing.T) {
	l, add := followedLog("chat-1")
	add(control.JournalRecord{Turn: "m1", State: "running", Text: "a long job"},
		control.JournalRecord{Turn: "m1", Kind: "text", Message: "first", Text: "I begin."},
		control.JournalRecord{Turn: "m1", Kind: "tool_use", Call: "slow", Tool: "Bash"},
		control.JournalRecord{Turn: "m1", Kind: "text_delta", Message: "open", Text: "half a "})
	for n := range 5 * consoleThreadRecords {
		call := control.Ref(fmt.Sprintf("c%d", n))
		add(control.JournalRecord{Turn: "m1", Kind: "tool_use", Call: call, Tool: "Read"},
			control.JournalRecord{Turn: "m2", State: "queued", Text: "and then"},
			control.JournalRecord{Turn: "m1", Kind: "tool_result", Call: call})
		if n == 0 {
			continue
		}
		if len(l.records) > consoleThreadRecords {
			t.Fatalf("%d records are held", len(l.records))
		}
		if n%997 == 0 {
			if got := vm.ProjectThread(l.snapshot().records); got.Resync {
				t.Fatalf("a gap after %d calls", n)
			}
		}
	}
}

// The middle goes without a gap: a call and a message that go on over the cut do
// not lose their place, and the numbers are those of the journal.
func TestMiddleOfALongTurn(t *testing.T) {
	l, add := followedLog("chat-1")
	add(control.JournalRecord{Turn: "m1", State: "running", Text: "a long job"},
		control.JournalRecord{Turn: "m1", Kind: "text", Message: "first", Text: "I begin."},
		control.JournalRecord{Turn: "m1", Kind: "tool_use", Call: "slow", Tool: "Bash"},
		control.JournalRecord{Turn: "m1", Kind: "text_delta", Message: "open", Text: "half a "})
	number := uint64(4)
	calls := func(n int) {
		for range n {
			number++
			call := control.Ref(fmt.Sprintf("c%d", number))
			add(control.JournalRecord{Turn: "m1", Kind: "tool_use", Call: call, Tool: "Read"}, control.JournalRecord{Turn: "m1", Kind: "tool_result", Call: call})
			number++
		}
	}
	calls(consoleThreadRecords)
	number++
	mark := l.mark()
	add(control.JournalRecord{Turn: "m1", Kind: "tool_use", Call: "late", Tool: "Bash"})
	calls(consoleThreadRecords)
	add(control.JournalRecord{Turn: "m1", Kind: "text_delta", Message: "open", Text: "sentence"},
		control.JournalRecord{Turn: "m1", Kind: "tool_result", Call: "slow"},
		control.JournalRecord{Turn: "m1", Kind: "tool_result", Call: "late"},
		control.JournalRecord{Turn: "m1", Kind: "text_delta", Message: "last", Text: "I am "},
		control.JournalRecord{Turn: "m1", Kind: "text_delta", Message: "last", Text: "done."})
	number += 5
	show := func() (vm.Thread, string) {
		snap := l.snapshot()
		got := consoleThreadPlaces(vm.ProjectThread(snap.records), snap.first)
		if got.Resync || !got.Truncated {
			t.Fatalf("resync %t, truncated %t", got.Resync, got.Truncated)
		}
		var text []string
		for _, turn := range got.Turns {
			for _, b := range turn.Blocks {
				if b.Kind == chattransport.EventText {
					text = append(text, b.Text)
				}
			}
		}
		return got, strings.Join(text, "|")
	}
	got, text := show()
	if text != "I begin.|I am done." {
		t.Fatalf("the turn shows %q", text)
	}
	blocks := got.Turns[0].Blocks
	if last := blocks[len(blocks)-1]; last.ID != number-1 {
		t.Errorf("the newest row has the number %d, want %d", last.ID, number-1)
	}
	for _, b := range blocks {
		if b.Text == "Bash" && b.State != vm.ThreadComplete {
			t.Errorf("a call that has ended is %s", b.State)
		}
	}
	if mark.took("") {
		t.Error("a message was taken although none was sent")
	}
	add(control.JournalRecord{Turn: "m1", Kind: "text", Message: "open", Text: "half a sentence, whole"},
		control.JournalRecord{Turn: "m1", Kind: "result"},
		control.JournalRecord{Turn: "m2", State: "running", Text: "thanks"},
		control.JournalRecord{Turn: "m2", Kind: "text", Message: "bye", Text: "Any time."})
	if got, text = show(); len(got.Turns) != 2 || text != "I begin.|I am done.|half a sentence, whole|Any time." || got.Turns[0].State != vm.ThreadComplete {
		t.Fatalf("%d turns, %q", len(got.Turns), text)
	}
	if want := fmt.Sprintf("t%d", number+3); got.Turns[1].ID != want {
		t.Errorf("the next turn is %s, want %s", got.Turns[1].ID, want)
	}
	if !mark.took("") {
		t.Error("the next message is not seen")
	}
}

// The time to the first words belongs to its turn also when the records before
// it were put together.
func TestFirstWordsAfterGatheredText(t *testing.T) {
	l, add := followedLog("chat-1")
	add(control.JournalRecord{Turn: "m1", State: "running", Text: "one"})
	for range 20 {
		add(control.JournalRecord{Turn: "m1", Kind: "text_delta", Message: "a", Text: "word "})
	}
	add(control.JournalRecord{Turn: "m1", Kind: "result"},
		control.JournalRecord{Turn: "m2", State: "running", Text: "two"})
	snap, wait := l.snapshot(), 3*time.Second
	snap.clock.id, snap.clock.times.FirstWords = "m2", &wait
	got := vm.ProjectThread(snap.records)
	snap.firstWords(&got)
	if len(got.Turns) != 2 || got.Turns[0].FirstWordsMs != nil || got.Turns[1].FirstWordsMs == nil || *got.Turns[1].FirstWordsMs != 3000 {
		t.Fatalf("the first words are not at the second turn: %+v", got.Turns)
	}
}

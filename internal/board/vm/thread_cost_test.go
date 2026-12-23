package vm

import (
	"strconv"
	"strings"
	"testing"

	ct "github.com/Zen1th53/marshal/internal/chattransport"
)

// BenchmarkProjectFullThread is the cost of masking the largest conversation
// that is shown: every turn and block in use, 32 KiB in each block.
func BenchmarkProjectFullThread(b *testing.B) {
	var records []ThreadRecord
	add := func(r ThreadRecord) {
		r.SessionID, r.Seq = "one", uint64(len(records)+1)
		records = append(records, r)
	}
	line := "The build of internal/board passed; see https://example.invalid/a?b=c and mail someone@example.invalid. "
	text := strings.Repeat(line, 32<<10/len(line)+1)[:32<<10]
	for i := range threadTurns {
		turn := "turn-" + strconv.Itoa(i)
		add(ThreadRecord{Turn: ct.Turn{Owner: true, ID: turn, Text: "question"}, State: ThreadRunning})
		for k := range threadBlocks {
			add(ThreadRecord{Event: ct.Event{Kind: ct.EventText, TurnID: turn, MessageID: turn + "-" + strconv.Itoa(k), Text: text}})
		}
		add(ThreadRecord{Event: ct.Event{Kind: ct.EventResult, TurnID: turn}})
	}
	for b.Loop() {
		if got := ProjectThread(records); len(got.Turns) == 0 {
			b.Fatal("no turns")
		}
	}
}

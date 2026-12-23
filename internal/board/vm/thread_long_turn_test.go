package vm

import (
	"fmt"
	"testing"

	"github.com/Zen1th53/marshal/internal/chattransport"
)

// However many texts and calls one turn has, its newest rows are shown.
func TestTurnWithManyRows(t *testing.T) {
	const rows = 5 * threadToolIDs
	for _, kind := range []string{"text", "call", "quiet call"} {
		var records []ThreadRecord
		add := func(r ThreadRecord) {
			r.SessionID, r.Seq = "s", uint64(len(records))+1
			records = append(records, r)
		}
		event := func(kind chattransport.EventKind, id string) ThreadRecord {
			e := chattransport.Event{Kind: kind, TurnID: "a"}
			if kind == chattransport.EventText {
				e.MessageID, e.Text = id, "text "+id
			} else {
				e.ToolID, e.ToolName = id, "Read"
			}
			return ThreadRecord{Event: e}
		}
		add(ThreadRecord{Turn: chattransport.Turn{ID: "a", Text: "go", Owner: true}, State: ThreadRunning})
		for i := range rows {
			id := fmt.Sprintf("n%d", i)
			if kind == "text" {
				add(event(chattransport.EventText, id))
				continue
			}
			use := event(chattransport.EventToolUse, id)
			if kind == "quiet call" {
				use.Quiet = "read"
			}
			add(use)
			add(event(chattransport.EventToolResult, id))
		}
		got := ProjectThread(records)
		if got.Resync {
			t.Fatalf("%s: the replay ends early", kind)
		}
		blocks := got.Turns[0].Blocks
		last := blocks[len(blocks)-1]
		switch kind {
		case "text":
			if want := fmt.Sprintf("text n%d", rows-1); last.Text != want || blocks[0].Text != "text n0" {
				t.Errorf("texts from %q to %q", blocks[0].Text, last.Text)
			}
			// A message whose earlier part was let go cannot be checked for
			// secrets as a whole, so nothing of the turn is shown.
			gone := event(chattransport.EventText, fmt.Sprintf("n%d", rows/2))
			add(gone)
			held := ProjectThread(records).Turns[0].Blocks
			if held[len(held)-1].Text == gone.Event.Text {
				t.Error("text is shown that was not checked with its earlier part")
			}
		case "call":
			if last.ID != uint64(len(records))-1 || last.State != ThreadComplete {
				t.Errorf("the newest call is %+v", last)
			}
		default:
			if last.Count != rows {
				t.Errorf("%d calls in the group", last.Count)
			}
		}
	}
}

// A source says what it left out. A gap it does not name still ends the replay.
func TestReplayWithNamedGap(t *testing.T) {
	for _, skipped := range []uint64{0, 6, 7} {
		got := ProjectThread([]ThreadRecord{
			{SessionID: "s", Seq: 1, Turn: chattransport.Turn{ID: "a", Text: "go", Owner: true}, State: ThreadRunning},
			{SessionID: "s", Seq: 2, Through: 4, Event: chattransport.Event{Kind: chattransport.EventTextDelta, TurnID: "a", MessageID: "m", Text: "one two three"}},
			{SessionID: "s", Seq: 11, Skipped: skipped, Event: chattransport.Event{Kind: chattransport.EventResult, TurnID: "a"}},
		})
		if whole := skipped == 6; got.Resync == whole || whole && !got.Truncated {
			t.Errorf("%d named: resync %t, truncated %t", skipped, got.Resync, got.Truncated)
		}
	}
}

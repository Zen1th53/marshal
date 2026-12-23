package vm

import (
	"reflect"
	"strconv"
	"strings"
	"testing"

	ct "github.com/Zen1th53/marshal/internal/chattransport"
	"github.com/Zen1th53/marshal/internal/redaction"
)

func TestThreadToolHeavyTail(t *testing.T) {
	for _, streamed := range []bool{false, true} {
		for _, early := range []bool{false, true} {
			rs := []ThreadRecord{ownerRecord(1, "a", ThreadRunning)}
			add := func(e ct.Event) uint64 {
				e.TurnID = "a"
				seq := uint64(len(rs) + 1)
				rs = append(rs, eventRecord(seq, e))
				return seq
			}
			var answer uint64
			if streamed {
				answer = add(ct.Event{Kind: ct.EventTextDelta, MessageID: "m", Text: "old"})
			}
			var ids []uint64
			hidden := ct.Event{Kind: ct.EventToolResult, ToolID: "8"}
			for i := 0; i < threadToolIDs; i++ {
				ids = append(ids, add(ct.Event{Kind: ct.EventToolUse, MessageID: "m", ToolID: strconv.Itoa(i), ToolName: "Read"}))
				if i == 8 && early {
					add(hidden)
				}
			}
			if !early {
				add(hidden)
			}
			add(ct.Event{Kind: ct.EventToolResult, ToolID: "0"})
			add(ct.Event{Kind: ct.EventToolResult, ToolID: strconv.Itoa(threadToolIDs - 1), IsError: true})
			if streamed {
				add(ct.Event{Kind: ct.EventTextDelta, MessageID: "m", Text: " draft"})
				live := ProjectThread(rs)
				if live.Resync || !live.Truncated || live.Turns[0].Blocks[threadBlocks-1] != (ThreadBlock{ID: answer, Kind: ct.EventText, Text: "old draft", State: ThreadStreaming}) {
					t.Fatal("lost active stream")
				}
			}
			final := add(ct.Event{Kind: ct.EventText, MessageID: "m", Text: "finished"})
			if !streamed {
				answer = final
			}
			for _, bad := range []ct.Event{hidden, {Kind: ct.EventToolUse, ToolID: "8", ToolName: "Read"}} {
				add(bad)
				if got := ProjectThread(rs); !got.Resync || got.Turns[0].State != ThreadUnavailable {
					t.Fatal("accepted duplicate hidden call or result")
				}
				rs = rs[:len(rs)-1]
			}
			add(ct.Event{Kind: ct.EventResult})
			got := ProjectThread(rs)
			if got.Resync || !got.Truncated || len(got.Turns) != 1 || got.Turns[0].State != ThreadComplete ||
				!reflect.DeepEqual(got, ProjectThread(append(rs, rs...))) || !reflect.DeepEqual(got, ProjectThreadWithSecrets(rs, []string{threadSentinel})) {
				t.Fatal("inconsistent replay")
			}
			b := got.Turns[0].Blocks
			if len(b) != threadBlocks || b[threadBlocks-1] != (ThreadBlock{ID: answer, Kind: ct.EventText, Text: "finished", State: ThreadComplete}) {
				t.Fatal("missing final answer")
			}
			for i, block := range b[:threadBlocks-1] {
				j := i
				if i >= threadBlocks/2 {
					j += len(ids) - (threadBlocks - 1)
				}
				state := ThreadUnavailable
				if i == 0 {
					state = ThreadComplete
				} else if i == threadBlocks-2 {
					state = ThreadFailed
				}
				if block != (ThreadBlock{ID: ids[j], Kind: ct.EventToolUse, Text: "Read", State: state}) {
					t.Fatalf("wrong tool at %d, streamed=%t early=%t", i, streamed, early)
				}
			}
		}
	}
}

func TestThreadFoldSafety(t *testing.T) {
	for _, tc := range []struct{ left, middle, right, known string }{
		{"pass", "word=", "QXZ", ""},
		{"password=", "ignored ", "QXZ", ""},
		{"cobalt-", "li", "lac", threadSentinel},
		{"cobalt-", "ignored ", "lilac", threadSentinel},
		{"", strings.Repeat(" ", threadBytes) + "cobalt-", "lilac", threadSentinel},
	} {
		rs := []ThreadRecord{ownerRecord(1, "a", ThreadRunning)}
		tools := func(n int) {
			for range n {
				rs = append(rs, eventRecord(uint64(len(rs)+1), ct.Event{TurnID: "a", Kind: ct.EventToolUse, ToolID: strconv.Itoa(len(rs)), ToolName: "Read"}))
			}
		}
		tools(7)
		rs = append(rs, textRecord(9, ct.EventText, "before "+tc.left), textRecord(10, ct.EventText, tc.middle),
			textRecord(11, ct.EventTextDelta, tc.right[:1]), textRecord(12, ct.EventTextDelta, tc.right[1:]+" after"))
		if tc.middle == "li" {
			rs[9].Event.MessageID = "other" // continuation across message IDs
		}
		tools(6)
		rs = append(rs, knownText(19, ct.EventText, "answer", "finished"))
		for _, final := range []bool{false, true} {
			if final {
				rs = append(rs, textRecord(20, ct.EventText, tc.right+" after"))
			}
			got := ProjectThreadWithSecrets(rs, []string{tc.known})
			if got.Resync || !got.Truncated || len(got.Turns) != 1 || len(got.Turns[0].Blocks) != threadBlocks {
				t.Fatal("invalid folded replay")
			}
			b := got.Turns[0].Blocks
			if b[7].ID != 9 || b[8].ID != 11 || b[15].Text != "finished" || strings.Contains(b[8].Text, tc.right) ||
				strings.Contains(b[7].Text, "cobalt-") || !strings.Contains(b[7].Text+b[8].Text, redaction.Marker) {
				t.Fatal("fold disclosed a fragment or lost the answer")
			}
		}
	}
}

func TestThreadTailGap(t *testing.T) {
	rs := []ThreadRecord{ownerRecord(1, "a", ThreadRunning)}
	for i := 0; i < threadBlocks; i++ {
		rs = append(rs, eventRecord(uint64(len(rs)+1), ct.Event{TurnID: "a", Kind: ct.EventToolUse, ToolID: strconv.Itoa(i), ToolName: "Read"}))
	}
	const first = threadBlocks + 2
	rs = append(rs, textRecord(first, ct.EventTextDelta, "reply cobalt-"),
		textRecord(first+1, ct.EventTextDelta, "li"),
		textRecord(first+1, ct.EventTextDelta, "duplicate"),
		textRecord(first+3, ct.EventText, "unaccepted"))
	got := knownTurn(t, rs, threadSentinel)
	if !got.Resync || !got.Truncated || got.Turns[0].State != ThreadUnavailable ||
		got.Turns[0].Blocks[threadBlocks-1] != (ThreadBlock{ID: first, Kind: ct.EventText, State: ThreadUnavailable, Text: "reply " + redaction.Marker}) {
		t.Fatal("gap lost or disclosed the pending tail")
	}
	rs[len(rs)-1] = textRecord(first+2, ct.EventTextDelta, "lac done")
	got = knownTurn(t, rs, threadSentinel)
	if got.Resync || got.Turns[0].Blocks[threadBlocks-1] != (ThreadBlock{ID: first, Kind: ct.EventText, State: ThreadStreaming, Text: "reply " + redaction.Marker + " done"}) {
		t.Fatal("split tail or duplicate changed the stream")
	}
}

func TestThreadFoldScanLimit(t *testing.T) {
	rs := []ThreadRecord{ownerRecord(1, "a", ThreadRunning)}
	for i := 0; i <= threadBlocks; i++ {
		rs = append(rs, textRecord(uint64(len(rs)+1), ct.EventText, strings.Repeat("x", threadScanBytes)))
	}
	for _, got := range []Thread{ProjectThread(rs), ProjectThreadWithSecrets(rs, []string{threadSentinel})} {
		if !got.Truncated || got.Resync || len(got.Turns) != 1 || len(got.Turns[0].Blocks) != threadBlocks {
			t.Fatal("lost bounded turn")
		}
		for _, b := range got.Turns[0].Blocks {
			if b.Text != redaction.Marker {
				t.Fatal("incomplete scan exposed text")
			}
		}
	}
}

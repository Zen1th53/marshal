package vm

import (
	"reflect"
	"strings"
	"testing"
	"unicode/utf8"

	ct "github.com/Zen1th53/marshal/internal/chattransport"
	"github.com/Zen1th53/marshal/internal/redaction"
)

const threadSentinel = "cobalt-lilac"

func knownText(seq uint64, kind ct.EventKind, message, text string) ThreadRecord {
	return eventRecord(seq, ct.Event{Kind: kind, TurnID: "a", MessageID: message, Text: text})
}

func knownTurn(t *testing.T, records []ThreadRecord, values ...string) Thread {
	t.Helper()
	got := ProjectThreadWithSecrets(records, values)
	if !got.Available || len(got.Turns) != 1 {
		t.Fatal("lost accepted turn")
	}
	check := func(s string, limit int) {
		if !utf8.ValidString(s) || len(s) > limit {
			t.Fatal("invalid display field")
		}
		for _, v := range values {
			if strings.Contains(s, v) {
				t.Fatal("unmasked sentinel")
			}
		}
	}
	check(got.Turns[0].Prompt, threadBytes)
	for _, b := range got.Turns[0].Blocks {
		check(b.Text, threadTextBytes)
	}
	return got
}

// An answer is shown whole and a tool keeps its name, also one that Marshal's
// private instructions mention.
func TestThreadWholeAnswerAndToolName(t *testing.T) {
	const tool = "mcp__marshal__marshal_project_contract_inventory"
	answer := strings.Repeat("some words of a long answer\n", 300) + "the end"
	for _, kind := range []ct.EventKind{ct.EventText, ct.EventTextDelta} {
		got := knownTurn(t, []ThreadRecord{
			ownerRecord(1, "a", ThreadRunning),
			eventRecord(2, ct.Event{TurnID: "a", Kind: ct.EventToolUse, ToolID: "tool", ToolName: tool}),
			knownText(3, kind, "m", answer),
		}, threadSentinel)
		if b := got.Turns[0].Blocks; got.Truncated || len(b) != 2 || b[0].Text != tool || b[1].Text != answer {
			t.Fatalf("%s: %+v", kind, b)
		}
	}
}

func TestThreadKnownReplay(t *testing.T) {
	for _, id := range []string{"first", "second"} {
		records := []ThreadRecord{
			ownerRecord(1, "a", ThreadRunning),
			knownText(2, ct.EventText, "first", "before cobalt-"),
			eventRecord(3, ct.Event{TurnID: "a", Kind: ct.EventToolUse, ToolID: "tool", ToolName: "Read"}),
			knownText(4, ct.EventTextDelta, id, "li"),
			knownText(5, ct.EventTextDelta, id, "lac"),
			knownText(6, ct.EventText, id, "lilac after"),
			eventRecord(7, ct.Event{TurnID: "a", Kind: ct.EventResult}),
		}
		for n := 2; n <= len(records); n++ {
			got := knownTurn(t, records[:n], threadSentinel)
			b := got.Turns[0].Blocks
			if got.Resync || len(b) != min(n-1, 3) || b[0].Text != "before "+redaction.Marker {
				t.Fatalf("bad replay prefix at %d", n)
			}
			if n >= 3 && b[1].Text != "Read" {
				t.Fatal("intervening tool changed")
			}
			if n >= 4 {
				want := redaction.Marker
				if n >= 6 {
					want += " after"
				}
				if b[2].Text != want || b[2].ID != 4 {
					t.Fatalf("unsafe continuation at %d", n)
				}
			}
		}
	}
}

func TestThreadKnownClip(t *testing.T) {
	for _, pad := range []int{threadTextBytes - 4, threadTextBytes, threadTextBytes + 5} {
		prefix := strings.Repeat("x", pad)
		owner := ownerRecord(1, "a", ThreadRunning)
		owner.Turn.Text = prefix + threadSentinel
		records := []ThreadRecord{
			owner,
			knownText(2, ct.EventText, "first", prefix+"cobalt-"),
			knownText(3, ct.EventText, "second", "lilac after"),
			eventRecord(4, ct.Event{TurnID: "a", Kind: ct.EventResult}),
		}
		got := knownTurn(t, records, threadSentinel)
		row := got.Turns[0]
		want := (prefix + redaction.Marker)[:threadTextBytes]
		if !got.Truncated || row.Prompt != want[:threadBytes] || len(row.Blocks) != 2 || row.Blocks[0].Text != want || row.Blocks[1].Text != redaction.Marker+" after" {
			t.Fatal("clipping lost safe text or disclosed part of a split value")
		}
	}
}

func TestThreadKnownReplacementAndResync(t *testing.T) {
	records := []ThreadRecord{
		ownerRecord(1, "a", ThreadRunning),
		knownText(2, ct.EventTextDelta, "m", "cobalt-"),
		knownText(2, ct.EventTextDelta, "m", "duplicate"),
		knownText(3, ct.EventTextDelta, "m", "li"),
		knownText(5, ct.EventText, "m", "ordinary replacement"),
	}
	got := knownTurn(t, records, threadSentinel)
	row := got.Turns[0]
	if !got.Resync || row.State != ThreadUnavailable || len(row.Blocks) != 1 || row.Blocks[0].Text != redaction.Marker {
		t.Fatal("unsafe gap")
	}
	records[4].Seq = 4
	got = knownTurn(t, records, threadSentinel)
	if got.Resync || got.Turns[0].Blocks[0].Text != "ordinary replacement" {
		t.Fatal("retained superseded draft")
	}
	records[4].Event.Text = "final " + threadSentinel
	if knownTurn(t, records, threadSentinel).Turns[0].Blocks[0].Text != "final "+redaction.Marker {
		t.Fatal("unmasked replacement")
	}
}

func TestThreadKnownParity(t *testing.T) {
	records := []ThreadRecord{
		ownerRecord(1, "a", ThreadRunning),
		knownText(2, ct.EventText, "m", "ordinary prose 界"),
		knownText(3, ct.EventText, "m", " more words"),
		knownText(4, ct.EventText, "other", "password=synthetic"),
	}
	before := append([]ThreadRecord(nil), records...)
	want := ProjectThread(records)
	for _, known := range [][]string{nil, {}, {""}, {"unrelated-value"}} {
		if !reflect.DeepEqual(ProjectThreadWithSecrets(records, known), want) {
			t.Fatal("changed shared projection")
		}
	}
	if !reflect.DeepEqual(records, before) {
		t.Fatal("mutated replay")
	}
}

func TestThreadKnownOverlaps(t *testing.T) {
	records := []ThreadRecord{
		ownerRecord(1, "a", ThreadRunning),
		knownText(2, ct.EventText, "m", "start ababaβ"),
		eventRecord(3, ct.Event{TurnID: "a", Kind: ct.EventToolUse, ToolID: "tool", ToolName: threadSentinel}),
		knownText(4, ct.EventText, "other", "ordinary"),
		knownText(5, ct.EventText, "m", "γ end"),
	}
	b := knownTurn(t, records, "aba", "baβγ", threadSentinel).Turns[0].Blocks
	if len(b) != 4 || b[0].Text != "start "+redaction.Marker || b[1].Text != redaction.Marker || b[2].Text != "ordinary" || b[3].Text != redaction.Marker+" end" {
		t.Fatal("missed overlap or changed intervening text")
	}
}

func TestThreadKnownBounds(t *testing.T) {
	records := []ThreadRecord{ownerRecord(1, "a", ThreadRunning), knownText(2, ct.EventText, "m", threadSentinel)}
	for _, known := range [][]string{make([]string, threadKnownValues+1), {strings.Repeat("z", threadScanBytes+1)}, {"\xff"}, {redaction.Marker}} {
		if got := ProjectThreadWithSecrets(records, known); !got.Truncated || got.Available || len(got.Turns) != 0 {
			t.Fatal("accepted invalid policy")
		}
	}
	if got := ProjectThreadWithSecrets(make([]ThreadRecord, threadKnownRecords+1), []string{threadSentinel}); !got.Truncated || got.Available {
		t.Fatal("unbounded replay")
	}
	for _, s := range []string{strings.Repeat("v", threadScanBytes+1), "\xff", "cobalt-\x1b[0mlilac"} {
		records[1] = knownText(2, ct.EventTextDelta, "m", s)
		records = append(records[:2], knownText(3, ct.EventText, "other", "lilac"))
		got := knownTurn(t, records, threadSentinel)
		if !got.Truncated || got.Turns[0].Blocks[1].Text != redaction.Marker {
			t.Fatal("ambiguous source disclosed continuation")
		}
	}
	known := make([]string, threadKnownValues)
	for i := range known {
		known[i] = threadSentinel
	}
	records = records[:1]
	for i := 0; i < 5; i++ {
		records = append(records, knownText(uint64(i+2), ct.EventText, "m", strings.Repeat("x", threadScanBytes)))
	}
	got := knownTurn(t, records, known...)
	if !got.Truncated || got.Turns[0].Blocks[0].Text != redaction.Marker {
		t.Fatal("masking work limit ignored")
	}
}

func TestThreadKnownAmbiguity(t *testing.T) {
	for _, text := range []string{
		"password=synthetic " + threadSentinel,
		"prefix " + threadSentinel,
	} {
		records := []ThreadRecord{
			ownerRecord(1, "a", ThreadRunning),
			knownText(2, ct.EventText, "m", text),
		}
		got := knownTurn(t, records, threadSentinel, "prefix "+redaction.Marker)
		if !got.Truncated || got.Turns[0].Blocks[0].Text != redaction.Marker {
			t.Fatal("ambiguous offsets or replacement collision left prose visible")
		}
	}
}

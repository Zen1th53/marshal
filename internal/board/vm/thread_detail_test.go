package vm

import (
	"testing"
	"time"

	ct "github.com/Zen1th53/marshal/internal/chattransport"
)

func TestThreadNotesQuietCallsAndTimes(t *testing.T) {
	start := time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)
	var records []ThreadRecord
	add := func(e ct.Event, d RecordDetail) {
		d.At = start.Add(time.Duration(len(records)) * time.Second)
		if e.Kind != ct.EventSession {
			e.TurnID = "a"
		}
		r := eventRecord(uint64(len(records)+1), e)
		r.RecordDetail = d
		records = append(records, r)
	}
	first := ownerRecord(1, "a", ThreadRunning)
	first.At = start
	records = append(records, first)
	add(ct.Event{Kind: ct.EventSession}, RecordDetail{Note: NoteModel, Detail: "The model changed: a → b"})
	for range 2 {
		add(ct.Event{Kind: ct.EventError}, RecordDetail{Note: NoteRetry, Detail: "Codex tries again: no answer"})
	}
	quiet := func(id, action, detail string, failed bool) {
		add(ct.Event{Kind: ct.EventToolUse, ToolID: id, ToolName: "Read"}, RecordDetail{Quiet: action, Detail: detail})
		add(ct.Event{Kind: ct.EventToolResult, ToolID: id, IsError: failed}, RecordDetail{})
	}
	quiet("r0", "read", "missing.go", true)
	for i := range 20 { // more than a turn has rows
		quiet("r"+string(rune('a'+i)), "read", string(rune('a'+i))+".go", false)
	}
	quiet("s", "search", "TODO", false)
	quiet("bad", "read", "gone.go", true)
	add(ct.Event{Kind: ct.EventToolUse, ToolID: "run", ToolName: "shell"}, RecordDetail{Detail: "go build ./..."})
	add(ct.Event{Kind: ct.EventToolResult, ToolID: "run"}, RecordDetail{HasOutput: true, OutputCut: true})
	words := int64(1500)
	add(ct.Event{Kind: ct.EventResult}, RecordDetail{Engine: "codex", Model: "b", FirstWordsMs: &words})

	got := ProjectThread(records)
	if got.Resync || got.Truncated || len(got.Turns) != 1 {
		t.Fatalf("%+v", got)
	}
	turn := got.Turns[0]
	if turn.StartedAt == nil || !turn.StartedAt.Equal(start) || turn.FinishedAt == nil || turn.Engine != "codex" || turn.Model != "b" || turn.FirstWordsMs == nil {
		t.Errorf("figures: %+v", turn.TurnFigures)
	}
	want := []ThreadBlock{
		{Kind: BlockNote, State: ThreadComplete, BlockDetail: BlockDetail{Note: NoteModel, Detail: "The model changed: a → b"}},
		{Kind: BlockNote, State: ThreadComplete, BlockDetail: BlockDetail{Note: NoteRetry, Detail: "Codex tries again: no answer", Count: 2}},
		{Kind: ct.EventToolUse, State: ThreadFailed, Text: "Read", BlockDetail: BlockDetail{Detail: "missing.go"}},
		{Kind: BlockToolGroup, State: ThreadComplete, Text: "Explored: read 20 files, 1 search", BlockDetail: BlockDetail{Count: 21}},
		{Kind: ct.EventToolUse, State: ThreadFailed, Text: "Read", BlockDetail: BlockDetail{Detail: "gone.go"}},
		{Kind: ct.EventToolUse, State: ThreadComplete, Text: "shell", BlockDetail: BlockDetail{Detail: "go build ./...", HasOutput: true, OutputCut: true}},
	}
	if len(turn.Blocks) != len(want) {
		t.Fatalf("%d rows: %+v", len(turn.Blocks), turn.Blocks)
	}
	seen := map[uint64]bool{}
	for i, b := range turn.Blocks {
		if b.At == nil || seen[b.ID] || b.Kind != BlockNote && b.TookMs == nil {
			t.Errorf("row %d has no time or no number of its own: %+v", i, b)
		}
		seen[b.ID] = true
		if b.Kind == BlockToolGroup {
			b.Detail = ""
		}
		b.ID, b.At, b.TookMs = 0, nil, nil
		if b != want[i] {
			t.Errorf("row %d: %+v, want %+v", i, b, want[i])
		}
	}
}

package console

import (
	"strings"
	"testing"
	"time"

	"github.com/Zen1th53/marshal/internal/board/vm"
	ct "github.com/Zen1th53/marshal/internal/chattransport"
)

func ptr[T any](v T) *T { return &v }

var threadStart = time.Date(2026, 1, 2, 10, 0, 0, 0, time.UTC)

// The line under a reply holds only what is known. A figure of zero is known.
func TestThreadFiguresSayOnlyWhatIsKnown(t *testing.T) {
	start, end := threadStart, threadStart.Add(62*time.Second)
	finished := "finished " + end.Local().Format("15:04")
	for _, c := range []struct {
		name string
		turn vm.ThreadTurn
		want string
	}{
		{"nothing", vm.ThreadTurn{}, ""},
		{"only the end", vm.ThreadTurn{TurnFigures: vm.TurnFigures{FinishedAt: &end}}, finished},
		{"only the start", vm.ThreadTurn{TurnFigures: vm.TurnFigures{StartedAt: &start}}, ""},
		{"both", vm.ThreadTurn{TurnFigures: vm.TurnFigures{StartedAt: &start, FinishedAt: &end}}, "Took 1m 02s · " + finished},
		{"an end before the start", vm.ThreadTurn{TurnFigures: vm.TurnFigures{StartedAt: ptr(end.Add(time.Minute)), FinishedAt: &end}}, finished},
		{"no time at all", vm.ThreadTurn{TurnFigures: vm.TurnFigures{StartedAt: &time.Time{}, FinishedAt: &time.Time{}}}, ""},
		{"no model time", vm.ThreadTurn{TurnFigures: vm.TurnFigures{OutputTokens: ptr(int64(6200)), Engine: "claude", Model: "small"}}, "6200 out · claude / small"},
		{"zeros", vm.ThreadTurn{TurnFigures: vm.TurnFigures{OutputTokens: ptr(int64(0)), FirstWordsMs: ptr(int64(0)), ModelMs: ptr(int64(0))}}, "0 out · first words 0 ms"},
		{"zero tokens in some time", vm.ThreadTurn{TurnFigures: vm.TurnFigures{OutputTokens: ptr(int64(0)), ModelMs: ptr(int64(1000))}}, "0 out · 0.0 tok/s"},
		{"a rate", vm.ThreadTurn{TurnFigures: vm.TurnFigures{OutputTokens: ptr(int64(100)), ModelMs: ptr(int64(1500)), FirstWordsMs: ptr(int64(1240)), Model: "small"}}, "100 out · first words 1.2 s · 66.7 tok/s · small"},
		{"Codex gives no model time of its own", vm.ThreadTurn{TurnFigures: vm.TurnFigures{OutputTokens: ptr(int64(100)), ModelMs: ptr(int64(2000)), Engine: "Codex"}}, "100 out · Codex"},
		{"broken figures", vm.ThreadTurn{TurnFigures: vm.TurnFigures{OutputTokens: ptr(int64(-1)), FirstWordsMs: ptr(int64(-5)), ModelMs: ptr(int64(9))}}, ""},
	} {
		c.turn.ID, c.turn.Prompt, c.turn.State = "a", "Question", vm.ThreadComplete
		c.turn.Blocks = []vm.ThreadBlock{{ID: 1, Kind: ct.EventText, State: vm.ThreadComplete, Text: "Reply."}}
		v := ThreadView{Cols: 120, Rows: 20, Plain: true, Now: end.Add(time.Hour)}
		got := threadGrid(t, v, vm.Thread{Available: true, Turns: []vm.ThreadTurn{c.turn}}, ThreadScroll{})
		_, after, _ := strings.Cut(got, "Reply.")
		if got := strings.TrimSpace(after); got != c.want {
			t.Errorf("%s: %q, want %q", c.name, got, c.want)
		}
	}
}

// Repeated notes are one line with their count, and a call says how long it
// took, or runs, only when that is on record.
func TestThreadNotesAndCallTimes(t *testing.T) {
	for _, c := range []struct {
		block vm.ThreadBlock
		want  string
	}{
		{vm.ThreadBlock{BlockDetail: vm.BlockDetail{Note: vm.NoteModel}}, "Model changed"},
		{vm.ThreadBlock{BlockDetail: vm.BlockDetail{Note: vm.NoteRetry, Count: 3}}, "Retrying (x3)"},
		{vm.ThreadBlock{BlockDetail: vm.BlockDetail{Note: vm.NoteRetry, Count: 1, Detail: "Trying again"}}, "Trying again"},
		{vm.ThreadBlock{BlockDetail: vm.BlockDetail{Note: vm.NoteCompacted}}, "The conversation was shortened"},
		{vm.ThreadBlock{BlockDetail: vm.BlockDetail{Note: vm.NoteWarning, Detail: "low\x1bdisk", Count: 2}}, "low disk (x2)"},
	} {
		if got := noteText(c.block); got != c.want {
			t.Errorf("%+v: %q, want %q", c.block, got, c.want)
		}
	}
	now := threadStart.Add(3 * time.Second)
	for _, c := range []struct {
		block vm.ThreadBlock
		want  string
	}{
		{vm.ThreadBlock{State: vm.ThreadComplete, BlockDetail: vm.BlockDetail{TookMs: ptr(int64(0))}}, "0 ms"},
		{vm.ThreadBlock{State: vm.ThreadComplete, BlockDetail: vm.BlockDetail{At: &threadStart}}, ""},
		{vm.ThreadBlock{State: vm.ThreadRunning, BlockDetail: vm.BlockDetail{At: &threadStart}}, "3.0 s"},
		{vm.ThreadBlock{State: vm.ThreadRunning, BlockDetail: vm.BlockDetail{At: ptr(now.Add(time.Second))}}, ""},
		{vm.ThreadBlock{State: vm.ThreadRunning, BlockDetail: vm.BlockDetail{At: &threadStart, TookMs: ptr(int64(61000))}}, "1m 01s"},
		{vm.ThreadBlock{State: vm.ThreadRunning}, ""},
	} {
		if got := toolTime(c.block, now); got != c.want {
			t.Errorf("%+v: %q, want %q", c.block, got, c.want)
		}
	}
}

func searchedThread() vm.Thread {
	text := func(id uint64, s string) vm.ThreadBlock {
		return vm.ThreadBlock{ID: id, Kind: ct.EventText, State: vm.ThreadComplete, Text: s}
	}
	return vm.Thread{Available: true, Turns: []vm.ThreadTurn{
		{ID: "a", Prompt: "Where is the İSTANBUL file?", State: vm.ThreadComplete, Blocks: []vm.ThreadBlock{
			{ID: 1, Kind: ct.EventToolUse, Text: "Read", State: vm.ThreadComplete, BlockDetail: vm.BlockDetail{Detail: "needle.txt"}},
			text(2, strings.Repeat("filler words go here ", 12)+"the NEEDLE stands here\nand on"),
		}},
		{ID: "m", FromMarshal: true, Prompt: "A notice of Marshal", State: vm.ThreadComplete, Blocks: []vm.ThreadBlock{text(3, "seen")}},
		{ID: "b", Prompt: "Another question", State: vm.ThreadInterrupted, Cut: "Cut off: the engine ended", Blocks: []vm.ThreadBlock{text(4, strings.Repeat("long reply\n", 30)+"end")}, After: "Codex goes on from here"},
	}}
}

// A match is a place in the text, not in the lines: the same one is in view
// at every width, also where a letter changes its length in lower case.
func TestThreadFindAcrossWraps(t *testing.T) {
	thread := searchedThread()
	for _, cols := range []int{24, 40, 80, 120} {
		l := ThreadView{Cols: cols, Rows: 8, Plain: true, Interactive: true}.Layout(thread)
		hits := l.Find("  needle ")
		if len(hits) != 2 || hits[0].block != 1 || hits[1].block != 2 {
			t.Fatalf("%d columns: %+v", cols, hits)
		}
		if got := strings.Join(l.Render(hits[1]), "\n"); !strings.Contains(got, "NEEDLE") {
			t.Errorf("%d columns: the match is not in view:\n%s", cols, got)
		}
		if hits := l.Find("file?"); len(hits) != 1 || hits[0].turn != "a" || hits[0].offset != strings.Index(thread.Turns[0].Prompt, "file?") {
			t.Errorf("%d columns: behind a letter that changes its length: %+v", cols, hits)
		}
	}
	l := ThreadView{Cols: 80, Rows: 8, Plain: true}.Layout(thread)
	if hits := l.Find(" \t "); hits != nil {
		t.Errorf("nothing was asked for: %+v", hits)
	}
	for _, query := range []string{"engine ended", "goes on from"} {
		if hits := l.Find(query); len(hits) != 1 || !hits[0].outcome || hits[0].turn != "b" {
			t.Errorf("%q: %+v", query, hits)
		}
	}
	// The turns of an earlier page come before, and a row that left is no match.
	before := l.Find("reply")
	thread.Turns = append([]vm.ThreadTurn{{ID: "0", Prompt: "An earlier reply", State: vm.ThreadComplete}}, thread.Turns...)
	hits := l.view.Layout(thread).Find("reply")
	if len(hits) != len(before)+1 || hits[0].turn != "0" || hits[1] != before[0] {
		t.Errorf("with an earlier page: %+v, before %+v", hits, before)
	}
	thread.Turns = thread.Turns[:2]
	if hits := l.view.Layout(thread).Find("reply"); len(hits) != 1 {
		t.Errorf("a row that left still matches: %+v", hits)
	}
}

// Going from prompt to prompt passes over notices of Marshal, stops at the
// first and follows the conversation again after the last.
func TestThreadPromptSteps(t *testing.T) {
	l := ThreadView{Cols: 60, Rows: 8, Plain: true, Interactive: true}.Layout(searchedThread())
	step := func(s ThreadScroll, delta int, want string) ThreadScroll {
		t.Helper()
		next := l.Prompt(s, delta)
		if next.turn != want {
			t.Errorf("from %+v by %d: %q, want %q", s, delta, next.turn, want)
		}
		return next
	}
	at := step(ThreadScroll{}, -1, "b")
	at = step(at, -1, "a")
	at = step(at, -1, "a")
	at = step(at, 1, "b")
	if step(at, 1, "") != (ThreadScroll{}) {
		t.Error("after the last prompt it does not follow")
	}
	step(ThreadScroll{turn: "b", block: 4, offset: 40}, -1, "b")
	step(ThreadScroll{turn: "gone", block: 9}, -1, "a")
	empty := ThreadView{Cols: 60, Rows: 8}.Layout(vm.Thread{Available: true})
	if s := (ThreadScroll{turn: "x"}); empty.Prompt(s, -1) != s || empty.Reply(s) != "" {
		t.Error("a step in an empty conversation")
	}
}

// The question of what is read stays on top while its reply is longer than the
// window, at every width and while the reply grows.
func TestThreadPromptStaysOnTop(t *testing.T) {
	thread := vm.Thread{Available: true, Turns: []vm.ThreadTurn{
		{ID: "a", Prompt: "The first question", State: vm.ThreadComplete, Blocks: []vm.ThreadBlock{{ID: 1, Kind: ct.EventText, State: vm.ThreadComplete, Text: strings.Repeat("old line\n", 20) + "old end"}}},
		{ID: "b", Prompt: "The second question", State: vm.ThreadRunning, Blocks: []vm.ThreadBlock{{ID: 2, Kind: ct.EventText, State: vm.ThreadStreaming, Text: strings.Repeat("new line\n", 20) + "new end"}}},
	}}
	for _, cols := range []int{40, 100} {
		v := ThreadView{Cols: cols, Rows: 9, Plain: true, Interactive: true, Now: threadStart}
		l := v.Layout(thread)
		if top := l.Render(ThreadScroll{})[0]; !strings.Contains(top, "The second question") {
			t.Errorf("%d columns, at the end: %q", cols, top)
		}
		at := l.Find("old end")[0]
		if top := l.Render(at)[0]; !strings.Contains(top, "The first question") {
			t.Errorf("%d columns, in the first reply: %q", cols, top)
		}
		grown := thread
		grown.Turns = append([]vm.ThreadTurn(nil), thread.Turns...)
		grown.Turns[1].Blocks = []vm.ThreadBlock{{ID: 2, Kind: ct.EventText, State: vm.ThreadStreaming, Text: thread.Turns[1].Blocks[0].Text + "\nmore\nmore"}}
		if was, now := strings.Join(l.Render(at)[:4], "\n"), strings.Join(v.Layout(grown).Render(at)[:4], "\n"); was != now {
			t.Errorf("%d columns: the reply below moved what is read:\n%s\n---\n%s", cols, was, now)
		}
	}
}

// A copy holds what was said, once, without clocks and without output.
func TestThreadCopyHoldsWhatWasSaid(t *testing.T) {
	thread := searchedThread()
	thread.Turns[0].Blocks[1].Text = "**Bold** and\n- a [masked] item"
	thread.Turns[0].FinishedAt, thread.Turns[0].OutputTokens = &threadStart, ptr(int64(5))
	thread.Turns[2].Blocks[0].Text = "ok"
	v := ThreadView{Cols: 30, Rows: 5, Interactive: true, Merges: map[string][]string{"a": {"order-1 merged"}}, Expanded: map[uint64]bool{1: true}, OutputID: 1, Output: "private output"}
	l := v.Layout(thread)
	got, turns := l.ConversationText()
	want := []string{"You: Where is the İSTANBUL file?", "Read needle.txt (done)", "Marshal: **Bold** and\n- a [masked] item", "order-1 merged", "Marshal: seen",
		"You: Another question", "Marshal: ok", strings.TrimSpace("Cut off: the engine ended\n\n" + thread.Turns[2].CutAdvice()), "Codex goes on from here"}
	if turns != 3 || got != strings.Join(want, "\n\n") {
		t.Errorf("%d turns:\n%s", turns, got)
	}
	if got := l.Reply(ThreadScroll{turn: "a"}); got != "**Bold** and\n- a [masked] item" {
		t.Errorf("one reply: %q", got)
	}
	if got := l.Reply(ThreadScroll{}); got != "ok" {
		t.Errorf("the newest reply: %q", got)
	}
}

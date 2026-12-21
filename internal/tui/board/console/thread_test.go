package console

import (
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"unicode"
	"unicode/utf8"

	"github.com/Zen1th53/marshal/internal/board/vm"
	ct "github.com/Zen1th53/marshal/internal/chattransport"
	"github.com/rivo/uniseg"
)

func threadFixture() vm.Thread {
	return vm.Thread{Available: true, Turns: []vm.ThreadTurn{
		{ID: "a", Prompt: "Check the exported file.", State: vm.ThreadComplete, Blocks: []vm.ThreadBlock{
			{ID: 2, Kind: ct.EventToolUse, Text: "Read", State: vm.ThreadComplete},
			{ID: 3, Kind: ct.EventToolUse, Text: "Compare", State: vm.ThreadFailed},
			{ID: 4, Kind: ct.EventText, Text: "The final newline is missing.", State: vm.ThreadComplete},
		}},
		{ID: "b", Prompt: "Keep the final newline.", State: vm.ThreadRunning, Blocks: []vm.ThreadBlock{
			{ID: 7, Kind: ct.EventToolUse, Text: "Edit", State: vm.ThreadRunning},
			{ID: 8, Kind: ct.EventText, Text: "Updating the export", State: vm.ThreadStreaming},
		}},
		{ID: "c", Prompt: "Check the empty file too.", State: vm.ThreadQueued},
	}}
}

var threadSGR = regexp.MustCompile("\x1b\\[(?:0|(?:1;)?38;5;[0-9]+;48;5;[0-9]+)m")

func threadGrid(t *testing.T, v ThreadView, snapshot vm.Thread, s ThreadScroll) string {
	t.Helper()
	layout := v.Layout(snapshot)
	lines := layout.Render(s)
	if len(lines) != max(0, v.Rows) && v.Cols > 0 {
		t.Fatal("wrong height")
	}
	if strings.Join(lines, "\n") != strings.Join(layout.Render(s), "\n") {
		t.Fatal("render changed layout")
	}
	for i, line := range lines {
		if !v.Plain {
			line = threadSGR.ReplaceAllString(line, "")
		}
		if !utf8.ValidString(line) || strings.IndexFunc(line, unicode.IsControl) >= 0 || strings.ContainsAny(line, "\u202e\u2066\u2028") || uniseg.StringWidth(line) != v.Cols {
			t.Fatalf("bad row %d at %d columns: %q", i, v.Cols, line)
		}
		lines[i] = strings.TrimRight(line, " ")
	}
	return strings.TrimRight(strings.Join(lines, "\n"), "\n") + "\n"
}

func TestThreadGolden(t *testing.T) {
	for _, tc := range []struct {
		name string
		view ThreadView
		bg   string
	}{
		{"dark-80x24", ThreadView{Cols: 80, Rows: 24 - 3}, "232"},
		{"light-120x40", ThreadView{Cols: 120, Rows: 40 - 3, Light: true, Expanded: map[uint64]bool{3: true}}, "231"},
		{"ascii-48x30", ThreadView{Cols: 48, Rows: 30 - 3, ASCII: true}, "232"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			v := tc.view
			got := threadGrid(t, v, threadFixture(), ThreadScroll{})
			if v.ASCII && len(got) != utf8.RuneCountInString(got) {
				t.Fatal("non-ASCII chrome")
			}
			if !strings.Contains(v.Layout(threadFixture()).Render(ThreadScroll{})[0], ";48;5;"+tc.bg+"m") {
				t.Fatal("wrong theme")
			}
			path := filepath.Join("..", "..", "testdata", "board", "console", "manual-thread-"+tc.name+".golden")
			want, err := os.ReadFile(path)
			if err != nil {
				t.Fatal(err)
			}
			if string(want) != got {
				t.Errorf("got:\n%s\nwant:\n%s", got, want)
			}
		})
	}
}

func TestThreadScroll(t *testing.T) {
	v := ThreadView{Cols: 20, Rows: 4, Plain: true}
	snapshot := threadFixture()
	b := &snapshot.Turns[1].Blocks[1]
	b.Text = "first\nsecond\nthird\nfourth\nfifth"
	l := v.Layout(snapshot)
	var anchor ThreadScroll
	for i := 0; i < len(l.rows); i++ {
		anchor = l.Scroll(anchor, -1)
		if strings.Contains(l.Render(anchor)[0], "second") {
			break
		}
	}
	b.Text += "\nsixth"
	snapshot.Turns[0].Blocks[2].Text = strings.Repeat("longer ", 30)
	v.Expanded = map[uint64]bool{2: true}
	v.Cols = 48
	got := threadGrid(t, v, snapshot, anchor)
	if !strings.HasPrefix(got, "   second\n") || !strings.Contains(got, "↓ more") || strings.Contains(got, "sixth") {
		t.Fatal(got)
	}
	l = v.Layout(snapshot)
	if l.Scroll(anchor, 999) != (ThreadScroll{}) {
		t.Fatal("did not resume following")
	}
	if got := threadGrid(t, v, snapshot, ThreadScroll{}); !strings.Contains(got, "queued") {
		t.Fatal(got)
	}
	snapshot.Turns = snapshot.Turns[2:]
	if got := threadGrid(t, v, snapshot, anchor); !strings.Contains(got, "empty file") {
		t.Fatal(got)
	}
}

func TestThreadReplay(t *testing.T) {
	v := ThreadView{Cols: 48, Rows: 10, Plain: true}
	records := []vm.ThreadRecord{
		{SessionID: "s", Seq: 1, Turn: ct.Turn{ID: "a", Owner: true, Text: "Question"}, State: vm.ThreadRunning},
		{SessionID: "s", Seq: 2, Event: ct.Event{TurnID: "a", MessageID: "m", Kind: ct.EventTextDelta, Text: "one"}},
	}
	next := records[1]
	next.Seq = 3
	next.Event.Text = " two"
	records = append(records, records[1], next)
	got := threadGrid(t, v, vm.ProjectThread(records), ThreadScroll{})
	if strings.Count(got, "one") != 1 || !strings.Contains(got, "one two▍") {
		t.Fatal(got)
	}
	next.Seq = 5
	next.Event.Text = " unseen"
	got = threadGrid(t, v, vm.ProjectThread(append(records, next)), ThreadScroll{})
	if strings.ContainsAny(got, "▍") || strings.Contains(got, "unseen") || !strings.Contains(got, "resync") || !strings.Contains(got, "unavailable") {
		t.Fatal(got)
	}
}

func TestThreadCells(t *testing.T) {
	snapshot := threadFixture()
	snapshot.Turns[0].Prompt = "改行 e\u0301 👩‍💻\n  code\t\r\x1b[2J\u202e"
	snapshot.Turns[0].Blocks[0].Text = strings.Repeat("広", 40) + "end\x07\n\u2066"
	snapshot.Turns[1].Blocks[1].Text = "\x9b\u2028\x1b]52;test\a"
	for w := 1; w <= 60; w++ {
		v := ThreadView{Cols: w, Rows: 100, Plain: w%2 == 0, ASCII: w%3 == 0, Expanded: map[uint64]bool{2: true}}
		got := threadGrid(t, v, snapshot, ThreadScroll{})
		if w == 48 && (!strings.Contains(got, "改行 e\u0301 👩‍💻") || !strings.Contains(got, "end") || !strings.Contains(got, "     code")) {
			t.Fatal(got)
		}
	}
}

func TestThreadObservations(t *testing.T) {
	v := ThreadView{Cols: 80, Rows: 20, Plain: true}
	snapshot := threadFixture()
	snapshot.Available = false
	if got := threadGrid(t, v, snapshot, ThreadScroll{}); got != " Transcript unavailable\n" {
		t.Fatal(got)
	}
	snapshot.Available = true
	snapshot.Truncated = true
	snapshot.Turns[0].State = vm.ThreadFailed
	snapshot.Turns[1].State = vm.ThreadInterrupted
	snapshot.Turns[1].Blocks[0].State = vm.ThreadUnavailable
	snapshot.Turns[1].Blocks[1].State = vm.ThreadInterrupted
	snapshot.Turns[2].State = vm.ThreadRefused
	got := threadGrid(t, v, snapshot, ThreadScroll{})
	for _, want := range []string{"truncated", "Turn failed", "unavailable", "Text interrupted", "Turn interrupted", "Turn refused"} {
		if !strings.Contains(got, want) {
			t.Errorf("missing %q in %s", want, got)
		}
	}
}

func TestThreadFollow(t *testing.T) {
	v := ThreadView{Cols: 48, Rows: 5, Plain: true}
	snapshot := vm.Thread{Available: true, Turns: []vm.ThreadTurn{{
		ID: "a", Prompt: "Question", State: vm.ThreadRunning,
		Blocks: []vm.ThreadBlock{{ID: 2, Kind: ct.EventText, State: vm.ThreadStreaming, Text: "first"}},
	}}}
	var latest ThreadScroll
	if v.Layout(snapshot).Scroll(latest, -1) != latest {
		t.Fatal("detached without scrollback")
	}
	block := &snapshot.Turns[0].Blocks[0]
	block.Text += "\nsecond\nthird\nfourth\nfifth"
	got := threadGrid(t, v, snapshot, latest)
	if strings.Contains(got, "first") || !strings.Contains(got, "fifth▍") {
		t.Fatal(got)
	}
	anchor := v.Layout(snapshot).Scroll(latest, -1)
	block.Text += "\nsixth"
	if got := threadGrid(t, v, snapshot, anchor); !strings.HasPrefix(got, "   first\n") {
		t.Fatal(got)
	}
	if got := threadGrid(t, v, snapshot, latest); !strings.Contains(got, "sixth▍") {
		t.Fatal(got)
	}
}

func TestThreadOutcomeAnchor(t *testing.T) {
	v := ThreadView{Cols: 80, Rows: 3, Plain: true}
	records := []vm.ThreadRecord{
		{SessionID: "s", Seq: 1, Turn: ct.Turn{ID: "a", Owner: true, Text: "Question"}, State: vm.ThreadRunning},
		{SessionID: "s", Seq: 2, Event: ct.Event{TurnID: "a", MessageID: "m", Kind: ct.EventText, Text: strings.Repeat("earlier\n", 30) + "last line"}},
		{SessionID: "s", Seq: 3, Turn: ct.Turn{ID: "b", Owner: true, Text: "Next question"}, State: vm.ThreadQueued},
	}
	l := v.Layout(vm.ProjectThread(records))
	anchor := l.Scroll(ThreadScroll{}, -1)
	if got := strings.TrimSpace(l.Render(anchor)[0]); got != "Turn running" {
		t.Fatal(got)
	}
	records = append(records, vm.ThreadRecord{SessionID: "s", Seq: 4, Event: ct.Event{TurnID: "a", Kind: ct.EventResult}})
	got := threadGrid(t, v, vm.ProjectThread(records), anchor)
	if got != "   last line\n\n ↓ more\n" {
		t.Fatal(got)
	}
}

func TestThreadWordWrap(t *testing.T) {
	v := ThreadView{Cols: 80, Rows: 3, Plain: true}
	snapshot := threadFixture()
	// Leave three cells before a four-cell word, with multibyte text before it.
	first := strings.Repeat("data ", 14) + "界."
	second := "when the export finishes."
	reply := first + " " + second
	snapshot.Turns[0].Blocks[2].Text = reply + "\n  next line"
	l := v.Layout(snapshot)
	top := l.Scroll(ThreadScroll{}, -len(l.rows))
	for i := 0; i < len(l.rows) && strings.TrimSpace(l.Render(top)[0]) != first; i++ {
		top = l.Scroll(top, 1)
	}
	anchor := l.Scroll(top, 1)
	if anchor.offset != len(first)+1 || !strings.HasPrefix(threadGrid(t, v, snapshot, anchor), "   "+second+"\n     next line\n") {
		t.Fatalf("wrong word boundary at %+v: %q", anchor, l.Render(anchor))
	}
	v.Cols = 120
	if got := threadGrid(t, v, snapshot, anchor); !strings.HasPrefix(got, "   "+reply+"\n     next line\n") {
		t.Fatal(got)
	}
	v.Cols, v.Rows = 9, 100
	snapshot.Turns[0].Blocks[2].Text = "  abc\n\nxy 👩‍💻界e\u0301広"
	if got := threadGrid(t, v, snapshot, ThreadScroll{}); !strings.Contains(got, "     abc\n\n   xy\n   👩‍💻界e\u0301\n   広\n") {
		t.Fatal(got)
	}
}

func TestThreadEmphasis(t *testing.T) {
	for _, tc := range []struct {
		view                        ThreadView
		bg, normal, accent, dim, ok string
	}{
		{ThreadView{Cols: 80, Rows: 24 - 3, Light: true}, "231", "233", "24", "240", "29"},
		{ThreadView{Cols: 120, Rows: 40 - 3}, "232", "253", "75", "247", "78"},
	} {
		v := tc.view
		styled := strings.Join(v.Layout(threadFixture()).Render(ThreadScroll{}), "\n")
		color := func(fg string) string { return "38;5;" + fg + ";48;5;" + tc.bg + "m" }
		for _, want := range []string{
			"\x1b[" + color(tc.accent) + " › \x1b[0m\x1b[1;" + color(tc.normal) + "Check the exported file.",
			"\x1b[" + color(tc.ok) + "   ✓ \x1b[0m\x1b[" + color(tc.dim) + "Read" + strings.Repeat(" ", v.Cols-18) + "complete ",
			"\x1b[" + color(tc.normal) + "   Updating the export\x1b[0m\x1b[" + color(tc.accent) + "▍",
		} {
			if !strings.Contains(styled, want) {
				t.Errorf("missing span %q", want)
			}
		}
		v.Plain = true
		if plain := strings.Join(v.Layout(threadFixture()).Render(ThreadScroll{}), "\n"); plain != threadSGR.ReplaceAllString(styled, "") {
			t.Fatal("styling changed cell content")
		}
	}
}

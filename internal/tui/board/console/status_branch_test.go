package console

import (
	"fmt"
	"strings"
	"testing"

	"github.com/Zen1th53/marshal/internal/board/vm"
	"github.com/Zen1th53/marshal/internal/settingscatalog"
)

func branchFixture(ids ...string) (StatusView, vm.Board) {
	v, b := statusFixture()
	n := func(i int) *int { return &i }
	v.Branch, v.Dirty = "", nil
	v.Preference.Layout = settingscatalog.StatusLayout(ids...)
	b.Repo = vm.RepoStatus{Branch: "topic", Dirty: n(3), Added: n(120), Removed: n(14), PullRequest: 707}
	return v, b
}

// Each part of the branch has its own tone, and a figure that is nothing is not
// there.
func TestStatusBranchTones(t *testing.T) {
	v, b := branchFixture("branch")
	line := v.RenderLine(b, 100)
	for text, tone := range map[string]int{" topic ": 253, "?3 ": 215, "+120 ": 78, "−14 ": 215} {
		if want := fmt.Sprintf("\x1b[38;5;%d;48;5;235m%s\x1b[0m", tone, text); !strings.Contains(line, want) {
			t.Errorf("missing %q in %q", want, line)
		}
	}
	if raw := statusRow(t, line, 100); !strings.Contains(raw, " topic ?3 +120 −14 · PR #707 ") {
		t.Errorf("line %q", raw)
	}
	v.ASCII = true
	if raw := statusRow(t, v.RenderLine(b, 100), 100); !strings.Contains(raw, " topic ?3 +120 -14 - PR #707 ") || strings.ContainsFunc(raw, func(r rune) bool { return r > 126 }) {
		t.Errorf("plain letters: %q", raw)
	}
	zero := 0
	b.Repo = vm.RepoStatus{Branch: "topic", Dirty: &zero, Added: &zero, Removed: &zero}
	if raw := statusRow(t, v.RenderLine(b, 100), 100); strings.ContainsAny(raw, "+?#") && !strings.Contains(raw, " ? keys ") || !strings.Contains(raw, " topic ") {
		t.Errorf("a clean branch: %q", raw)
	}
}

// A narrow line gives up the lines and the pull request before the workers.
func TestStatusBranchYieldsBeforeWorkers(t *testing.T) {
	v, b := branchFixture("mode", "branch", "task")
	b.Top.Workers, b.Lanes.Max = 2, 4
	gone := map[string]int{}
	for cols := 160; cols > 0; cols-- {
		raw := statusRow(t, v.RenderLine(b, cols), cols)
		for _, part := range []string{"PR #707", "+120", "workers 2/4"} {
			if !strings.Contains(raw, part) && gone[part] == 0 {
				gone[part] = cols
			}
		}
		if strings.Contains(raw, "+120") != strings.Contains(raw, "PR #707") {
			t.Fatalf("%d columns: a cut branch: %q", cols, raw)
		}
	}
	if gone["PR #707"] <= gone["workers 2/4"] {
		t.Errorf("the pull request left at %d columns, the workers at %d", gone["PR #707"], gone["workers 2/4"])
	}
}

// The workers are amber only when no place is free.
func TestStatusWorkersAtTheCap(t *testing.T) {
	for _, ascii := range []bool{false, true} {
		v, b := branchFixture("task")
		v.ASCII = ascii
		b.Lanes.Max = 2
		for workers, amber := range map[int]bool{1: false, 2: true, 3: true} {
			b.Top.Workers = workers
			line := v.RenderLine(b, 100)
			text := v.glyph("· ", "- ") + fmt.Sprintf("workers %d/2 ", workers)
			if raw := statusRow(t, line, 100); !strings.Contains(raw, text) {
				t.Fatalf("no workers in %q", raw)
			}
			if got := strings.Contains(line, "\x1b[38;5;215;48;5;235m"+text+"\x1b[0m"); got != amber {
				t.Errorf("ascii %v, %d of 2 workers: amber %v in %q", ascii, workers, got, line)
			}
		}
	}
}

// What the last answer took stands above the keys on a wide terminal and in the
// row of the tokens where there is room; the selected row alone has it.
func TestStatusPanelShowsTheLastAnswer(t *testing.T) {
	n := func(i int64) *int64 { return &i }
	for _, c := range []struct {
		cols   int
		inRow  bool
		absent bool
	}{{140, false, false}, {80, true, false}, {48, false, true}} {
		v, b := branchFixture("tokens", "branch")
		b.Marshal.Answer = vm.TokenSplit{Input: n(4000), CacheRead: n(32000), Output: n(6200)}
		const split = "in 4k · cache 32k · out 6.2k"
		for i, s := range v.Preference.Layout {
			v.Selected = i
			text := ""
			for _, row := range v.Panel(b, c.cols, 40) {
				text += statusSGR.ReplaceAllString(row, "") + "\n"
			}
			if s.ID != "tokens" || c.absent {
				if strings.Contains(text, "cache 32k") {
					t.Errorf("%d columns, %s selected:\n%s", c.cols, s.ID, text)
				}
				continue
			}
			want := "Last answer: " + split
			if c.inRow {
				want = " tok · " + split
			}
			if !strings.Contains(text, want) || c.inRow && strings.Contains(text, "Last answer") {
				t.Errorf("%d columns: no %q in\n%s", c.cols, want, text)
			}
		}
	}
}

// A long line of a worker's activity wraps inside the panel; a plain terminal
// gets only its letters.
func TestPanelTaskActivityWraps(t *testing.T) {
	for _, ascii := range []bool{false, true} {
		c, s := panelFixture()
		lane := vm.Lane{Task: "T1 Build"}
		lane.Doing = "running " + strings.Repeat("go test ./internal/synthetic ", 5) + "end"
		lane.TodoDone, lane.TodoTotal, lane.TodoNow = 3, 7, "Write the parser test…"
		s.Board.Lanes.Items = []vm.Lane{lane}
		var p Panels
		p.Key(c, "t")
		p.Sync(c, s)
		rows := p.Panel(c, StatusView{Plain: true, ASCII: ascii}, 80, 40)
		var text []string
		for _, row := range rows {
			raw := statusRow(t, row, 80)
			if ascii && strings.ContainsFunc(raw, func(r rune) bool { return r > 126 }) {
				t.Errorf("not plain: %q", raw)
			}
			text = append(text, strings.Fields(strings.Trim(raw, "│| "))...)
		}
		all := strings.Join(text, " ")
		todo := "3 of 7 · Write the parser test…"
		if ascii {
			todo = "3 of 7 - Write the parser test..."
		}
		if strings.Count(all, "./internal/synthetic") != 5 || !strings.Contains(all, " end ") || !strings.Contains(all, todo) {
			t.Errorf("ascii %v: lost words:\n%s", ascii, strings.Join(rows, "\n"))
		}
	}
}

// The line names how the conversation reaches its engine.
func TestStatusNamesTheConnection(t *testing.T) {
	v, b := branchFixture("engine")
	b.Marshal = vm.Marshal{Provider: "codex", Model: "fast", Effort: "high"}
	for connection, want := range map[string]string{"": " codex fast · high ", "direct": " codex fast · high · direct ", "ACP 2.17.0": " codex fast · high · ACP 2.17.0 "} {
		b.Marshal.Connection = connection
		if raw := statusRow(t, v.RenderLine(b, 100), 100); !strings.Contains(raw, want) {
			t.Errorf("%q: %q", connection, raw)
		}
	}
}

package console

import (
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/Zen1th53/marshal/internal/board/vm"
	"github.com/rivo/uniseg"
)

func running() vm.Board {
	b := vm.Board{
		Screen:      vm.ScreenRunning,
		Top:         vm.TopBar{WorkMode: "auto", State: "RUNNING", Run: "Preserve whitespace in exported text"},
		NowLine:     vm.NowLine{Work: "1 building", FromYouOK: true},
		Activity:    []vm.Event{{Text: "Started the export task"}, {Text: "Plan accepted"}},
		MarshalSays: vm.MarshalSays{Text: "I found a trailing newline in the export."},
	}
	for _, name := range []string{"goal", "reqs", "design", "arch", "tasks", "build", "review", "merge"} {
		stage := vm.Stage{Name: name, State: "done"}
		switch name {
		case "build":
			stage.State, stage.Note = "current", "1/3"
		case "review", "merge":
			stage.State = "todo"
		}
		b.Plan.Stages = append(b.Plan.Stages, stage)
	}
	return b
}

var sgr = regexp.MustCompile("\x1b\\[[0-9;]+m")

func grid(t *testing.T, v View, b vm.Board) string {
	t.Helper()
	lines := v.Render(b)
	if len(lines) != v.Rows {
		t.Fatalf("height %d, want %d", len(lines), v.Rows)
	}
	for i, line := range lines {
		s := sgr.ReplaceAllString(line, "")
		if !utf8.ValidString(s) || strings.ContainsAny(s, "\n\r\t\x1b\x07\u202e") || uniseg.StringWidth(s) != v.Cols {
			t.Fatalf("row %d at %dx%d: %q", i, v.Cols, v.Rows, s)
		}
		lines[i] = strings.TrimRight(s, " ")
	}
	return strings.Join(lines, "\n") + "\n"
}

func TestHome(t *testing.T) {
	idle := vm.Board{Screen: vm.ScreenReady, Top: vm.TopBar{WorkMode: "manual", State: "READY"}, NowLine: vm.NowLine{FromYouOK: true}}
	auto := running()
	decision := running()
	decision.Screen = vm.ScreenDecision
	decision.Decision = &vm.Decision{Title: "Keep the final newline?", Summary: "The text format allows both forms."}
	decision.Inbox = vm.Inbox{Count: 2, Lines: []string{"First", "Second"}}
	paused := running()
	paused.Screen = vm.ScreenPaused
	paused.Top.State = "PAUSED"
	paused.Paused = &vm.Paused{Title: "Usage limit reached", Cause: "The selected group is out of capacity.", Tasks: []vm.PausedTask{{Title: "Export", Kept: "Changes saved"}}}
	wide := idle
	wide.MarshalSays.Text = "改行を残します。 Keep cafe\u0301 and 👩‍💻 together."
	for _, tc := range []struct {
		name string
		v    View
		b    vm.Board
	}{
		{"idle-dark-48x30", View{Cols: 48, Rows: 30}, idle},
		{"idle-wide-26x9", View{Cols: 26, Rows: 9, Draft: "Keep the final newline 改行 👩‍💻"}, wide},
		{"auto-dark-80x24", View{Cols: 80, Rows: 24}, decision},
		{"auto-light-120x40", View{Cols: 120, Rows: 40, Light: true, Keys: true}, auto},
		{"paused-ascii-48x12", View{Cols: 48, Rows: 12, ASCII: true, Keys: true}, paused},
		{"paused-dark-80x24", View{Cols: 80, Rows: 24, Draft: "Keep the changes"}, paused},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got := grid(t, tc.v, tc.b)
			if tc.v.ASCII && len(got) != utf8.RuneCountInString(got) {
				t.Fatal("non-ASCII chrome")
			}
			file := filepath.Join("..", "..", "testdata", "board", "console", tc.name+".golden")
			want, err := os.ReadFile(file)
			if err != nil {
				t.Fatal(err)
			}
			if got != string(want) {
				t.Errorf("got:\n%s\nwant:\n%s", got, want)
			}
		})
	}
}

func TestResize(t *testing.T) {
	b := running()
	b.Decision = &vm.Decision{Title: "確認 👩‍💻", Summary: strings.Repeat("長い文", 30)}
	b.MarshalSays.Text = "\x1b[2J\r\n\u202etest\x07"
	for w := 1; w <= 120; w++ {
		for _, h := range []int{1, 2, 3, 4, 6, 10, 24} {
			v := View{Cols: w, Rows: h, Keys: w%2 == 0, Draft: "abc\x1b[2J\t👩‍💻e\u0301漢字", Status: func(_ vm.Board, room int) string { return strings.Repeat("界", room) + "\n" }}
			grid(t, v, b)
		}
	}
}

func TestModeAndEvidence(t *testing.T) {
	b := running()
	v := View{Cols: 80, Rows: 16, Plain: true}
	b.Top.WorkMode = "manual"
	s := grid(t, v, b)
	if strings.Contains(s, "Goal") || strings.Contains(s, "build") || strings.Contains(s, "Plan accepted") || !strings.Contains(s, b.MarshalSays.Text) {
		t.Fatal(s)
	}
	b.Top.WorkMode = "auto"
	b.LastRun = true
	b.NowLine.Work = "Last run: closed, not delivered"
	b.Plan.Stages[7].State = "done"
	s = grid(t, v, b)
	if !strings.Contains(s, b.NowLine.Work) || strings.Contains(s, "✓ deliver") || strings.Contains(s, "checked") {
		t.Fatal(s)
	}
	b.Paused = &vm.Paused{Title: "Pause details"}
	b.Decision = &vm.Decision{Title: "Plan changed", AnswerPending: true, Binding: "private binding"}
	s = grid(t, v, b)
	if !strings.Contains(s, "Answer pending") || strings.Contains(s, "Pause details") || strings.Contains(s, "private binding") {
		t.Fatal(s)
	}
	if got := strings.TrimSpace(grid(t, v, vm.Board{})); strings.Contains(got, "Nothing waits") || strings.Contains(got, "0%") || strings.Contains(got, "manual") {
		t.Fatal(got)
	}
}

func TestStatusSlot(t *testing.T) {
	v := View{Cols: 32, Rows: 5, Status: func(b vm.Board, room int) string {
		if room != 26 {
			t.Fatalf("space for status = %d", room)
		}
		return " " + b.Top.WorkMode + "\nextra"
	}}
	b := running()
	dark := v.Render(b)
	v.Light = true
	light := v.Render(b)
	if dark[4] == light[4] || !strings.Contains(dark[4], "\x1b[1;7;") || !strings.Contains(light[4], "\x1b[1;7;") {
		t.Fatal("missing inverse focus or theme")
	}
	if !strings.Contains(grid(t, v, b), " TYPE  auto extra") {
		t.Fatal("lost custom status")
	}
}

func TestIdleAndInbox(t *testing.T) {
	v := View{Cols: 48, Rows: 12}
	b := vm.Board{Top: vm.TopBar{State: "READY", WorkMode: "auto"}, NowLine: vm.NowLine{Work: "none yet", FromYouOK: true}, Marshal: vm.Marshal{ContextWindow: 8192, ContextPct: 25}}
	s := grid(t, v, b)
	if strings.Contains(s, "none yet") || !strings.Contains(s, "25%") || !strings.Contains(s, "8192") {
		t.Fatal(s)
	}
	b.Inbox = vm.Inbox{Count: 2, Lines: []string{"First item", "Second item"}}
	s = grid(t, v, b)
	if !strings.Contains(s, "1 of 2") || !strings.Contains(s, "First item") || strings.Contains(s, "Second item") || strings.Contains(s, "Nothing waits") || strings.Contains(s, "25%") {
		t.Fatal(s)
	}
}

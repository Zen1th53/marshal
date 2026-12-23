package console

import (
	"strings"
	"testing"

	"github.com/Zen1th53/marshal/internal/board/vm"
)

// The status line counts what waits as the window's title and the Web Board do,
// and shows no number that is not exact.
func TestStatusLineCountsWhatWaitsOnce(t *testing.T) {
	b := vm.Board{Top: vm.TopBar{WorkMode: "manual", Inbox: 3}, Decision: &vm.Decision{Title: "Allow it?"}}
	b.Inbox.Count = 3
	if s := (StatusView{Plain: true}).Line(b, 100); !strings.Contains(s, " 3 waits ") {
		t.Fatalf("exact count: %q", s)
	}
	b.Home.UnknownOverlap = true
	if s := (StatusView{Plain: true}).Line(b, 100); !strings.Contains(s, " waits ") || strings.Contains(s, "3") {
		t.Fatalf("count that is not exact: %q", s)
	}
	if s := strings.Join(View{Cols: 80, Rows: 20, Plain: true}.Render(b), "\n"); strings.Contains(s, "3 in inbox") {
		t.Fatalf("card:\n%s", s)
	}
}

func TestOnlyRowOfATranscriptIsTheConversation(t *testing.T) {
	thread := vm.Thread{Available: true, Truncated: true, Turns: []vm.ThreadTurn{{ID: "1", Prompt: "hello", State: vm.ThreadComplete}}}
	one := ThreadView{Cols: 60, Rows: 1, Plain: true}.Layout(thread).Render(ThreadScroll{})
	two := ThreadView{Cols: 60, Rows: 2, Plain: true}.Layout(thread).Render(ThreadScroll{})
	if len(one) != 1 || strings.Contains(one[0], "truncated") || !strings.Contains(two[0], "truncated") {
		t.Fatalf("one row: %q, two rows: %q", one, two)
	}
}

func TestAutoHeaderNamesTheGoalOfTheRun(t *testing.T) {
	b := vm.Board{Top: vm.TopBar{WorkMode: "auto", Run: "run 144061", State: "BUILDING"}, Plan: vm.Plan{Title: "3 tasks", Goal: "Export the report as text"}}
	if s := strings.Join(View{Cols: 80, Rows: 20, Plain: true}.Render(b), "\n"); !strings.Contains(s, "Goal  Export the report as text") {
		t.Fatalf("header:\n%s", s)
	}
}

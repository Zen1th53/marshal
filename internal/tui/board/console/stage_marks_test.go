package console

import (
	"strings"
	"testing"

	"github.com/Zen1th53/marshal/internal/board/vm"
)

// The stages of a run carry the shared marks, with plain letters where the
// terminal has no others.
func TestStageMarksInBothForms(t *testing.T) {
	stages := []vm.Stage{{Name: "goal", State: "done"}, {Name: "reqs", State: "done"}, {Name: "arch", State: "skipped"},
		{Name: "build", State: "current", Note: "2 of 3"}, {Name: "review", State: "todo"}, {Name: "merge", State: "todo"}}
	sign := func(state string, ascii bool) string { return vm.MarkOf(state).Sign(ascii) }
	for _, ascii := range []bool{false, true} {
		v := View{Cols: 100, Rows: 20, Plain: true, ASCII: ascii}
		want := sign("done", ascii) + " plan  - architecture  " + sign("current", ascii) + " build 2 of 3  " + sign("todo", ascii) + " review  " + sign("todo", ascii) + " deliver"
		got := strings.TrimSpace(v.stages(stages, false, 100))
		if got != want {
			t.Errorf("ascii %v:\n got %q\nwant %q", ascii, got, want)
		}
		if ascii && strings.ContainsFunc(got, func(r rune) bool { return r > 126 }) {
			t.Errorf("not plain: %q", got)
		}
		narrow := strings.TrimSpace(v.stages(stages, false, 57))
		if !strings.Contains(narrow, "- arch ") || strings.Contains(narrow, "2 of 3") {
			t.Errorf("narrow: %q", narrow)
		}
		if got := strings.TrimSpace(v.stages(stages, false, 20)); got != sign("current", ascii)+" build" {
			t.Errorf("only the running stage fits: %q", got)
		}
	}
	// All merged, but not on the owner's branch yet: the delivery goes on.
	merged := []vm.Stage{{Name: "build", State: "done"}, {Name: "review", State: "done"}, {Name: "merge", State: "done"}}
	v := View{Cols: 100, Rows: 20, Plain: true, ASCII: true}
	if got := v.stages(merged, false, 100); !strings.Contains(got, sign("current", true)+" deliver") {
		t.Errorf("before the delivery: %q", got)
	}
	if got := v.stages(merged, true, 100); !strings.Contains(got, sign("done", true)+" deliver") {
		t.Errorf("after the delivery: %q", got)
	}
}

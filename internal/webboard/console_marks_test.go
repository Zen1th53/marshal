package webboard

import (
	"strings"
	"testing"

	"github.com/Zen1th53/marshal/internal/board/vm"
)

// The page and the terminal show the same mark and word for a state.
func TestConsoleMarksMatchTerminal(t *testing.T) {
	source, err := pageFS.ReadFile("page/console-marks.js")
	if err != nil {
		t.Fatal(err)
	}
	if got := strings.Count(string(source), ": mark("); got != len(vm.Marks()) {
		t.Errorf("the page has %d marks, the terminal %d", got, len(vm.Marks()))
	}
	for _, m := range vm.Marks() {
		if !strings.Contains(string(source), `mark("`+m.Glyph+`", "`+m.Word+`")`) {
			t.Errorf("the page has no mark %s %s", m.Glyph, m.Word)
		}
	}
	if static["/console-marks.js"].name != "page/console-marks.js" {
		t.Error("the page's marks are not served")
	}
}

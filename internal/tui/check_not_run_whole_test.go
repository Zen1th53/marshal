package tui

import (
	"strings"
	"testing"

	"github.com/Zen1th53/marshal/internal/board/vm"
)

// The reason why a check did not run is said whole on a narrow Board: nothing
// of it is cut, and no row is wider than the screen.
func TestReasonOfACheckThatDidNotRunIsWhole(t *testing.T) {
	const reason = "check not run: python3 -m unittest discover -s tests -p test_*.py: exit 127: python3: command not found; make integration: it did not start within 30 minutes"
	b := homeRunning()
	b.NowLine.Work = "delivered · " + reason
	if !b.NowLine.SaysCheckNotRun() {
		t.Fatal("the line is not known as a check that did not run")
	}
	for _, cols := range []int{80, 60} {
		for _, unicode := range []bool{true, false} {
			v := boardVisual{theme: NewTheme(ThemeNoColor, unicode, false), now: b.Top.Clock}
			frame := renderHome(v, b, homePrimaryOf(b, homeIn{}), cols, 24)
			for i, row := range frame {
				if n := VisibleLen(row); n != cols {
					t.Errorf("%d columns: row %d is %d cells wide", cols, i, n)
				}
			}
			text := strings.Join(strings.Fields(strings.Join(frame, " ")), " ")
			if !strings.Contains(text, reason) {
				t.Errorf("%d columns, unicode %v: the reason is cut:\n%s", cols, unicode, strings.Join(frame, "\n"))
			}
		}
	}
	if (vm.NowLine{Work: "delivered"}).SaysCheckNotRun() {
		t.Error("a delivery alone says that a check did not run")
	}
}

package tui

import (
	"strings"
	"testing"

	"github.com/Zen1th53/marshal/internal/hostwatch"
)

func TestHostPolicyColumns(t *testing.T) {
	snap := hostSnapshot{Policy: hostwatch.DefaultPolicy()}
	for _, width := range []int{60, 80, 120} {
		for _, unicode := range []bool{true, false} {
			v := boardVisual{theme: NewTheme(ThemeNoColor, unicode, false)}
			lines := v.hostPolicy(snap, width)
			stateAt := strings.Index(lines[1], "state")
			actionAt := strings.Index(lines[1], "action")
			for _, row := range lines[2:] {
				state := strings.Index(row, "n/a")
				action := strings.Index(row, "  log")
				if action < 0 {
					action = strings.Index(row, "  ask")
				}
				if action < 0 {
					action = strings.Index(row, "  notice")
				}
				if state < 2 || row[state-2:state] != "  " || VisibleLen(row[:state]) != stateAt ||
					action < 0 || VisibleLen(row[:action+2]) != actionAt || VisibleLen(row) != width {
					t.Errorf("width %d, Unicode %t, misaligned policy row %q", width, unicode, row)
				}
			}
		}
	}
}

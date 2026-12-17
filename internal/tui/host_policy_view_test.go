package tui

import (
	"strings"
	"testing"

	"github.com/Zen1th53/marshal/internal/hostwatch"
)

func TestHostPolicyColumns(t *testing.T) {
	// No samples: since v0.8.6 every rule reads n/a with its reason in the
	// action column ("no CPU package temperature reading"), wrapped under
	// itself where the column is narrow, never cut.
	snap := hostSnapshot{Policy: hostwatch.DefaultPolicy()}
	for _, width := range []int{60, 80, 120} {
		for _, unicode := range []bool{true, false} {
			v := boardVisual{theme: NewTheme(ThemeNoColor, unicode, false)}
			lines := v.hostPolicy(snap, width)
			header := []rune(lines[1])
			stateAt := strings.Index(string(header), "state")
			actionAt := strings.Index(string(header), "action")
			stateAt, actionAt = len([]rune(string(header)[:stateAt])), len([]rune(string(header)[:actionAt]))
			for _, line := range lines[2:] {
				row := []rune(line)
				if VisibleLen(line) != width || len(row) != width {
					t.Errorf("width %d, Unicode %t, policy row is %d wide: %q", width, unicode, VisibleLen(line), line)
					continue
				}
				blank := func(from, to int) bool { return strings.TrimSpace(string(row[from:to])) == "" }
				if row[0] == ' ' {
					// A wrapped action: only the action column has text.
					if !blank(0, actionAt) || row[actionAt] == ' ' {
						t.Errorf("width %d, Unicode %t, misaligned wrapped action %q", width, unicode, line)
					}
					continue
				}
				if !blank(stateAt-2, stateAt) || row[stateAt] == ' ' || !blank(actionAt-2, actionAt) || row[actionAt] == ' ' {
					t.Errorf("width %d, Unicode %t, misaligned policy row %q", width, unicode, line)
				}
			}
		}
	}
}

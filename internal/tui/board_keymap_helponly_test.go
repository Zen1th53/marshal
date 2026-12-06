package tui

import (
	"strings"
	"testing"
)

// The help lists the work-mode chord and the Manual /marshal steps, but the
// palette never offers them: it cannot send a Shift chord, and a palette row
// never shows a typed /command.
func TestHelpOnlyRowsStayOutOfThePalette(t *testing.T) {
	helpOnly := map[string]bool{}
	for _, k := range boardKeymap {
		if k.HelpOnly {
			helpOnly[k.ID] = true
		}
	}
	for _, id := range []string{"home.workmode", "manual.stages"} {
		if !helpOnly[id] {
			t.Errorf("%s is not a help-only row", id)
		}
	}
	for _, a := range boardPaletteActions(nil) {
		if helpOnly[a.ID] {
			t.Errorf("the palette offers the help-only row %s", a.ID)
		}
		if sc := strings.TrimSpace(a.Shortcut); len(sc) > 1 && strings.HasPrefix(sc, "/") {
			t.Errorf("palette row %s shows the /command %q", a.ID, a.Shortcut)
		}
	}
}

//go:build linux

package tui

import (
	"fmt"
	"strings"
	"testing"

	"github.com/Zen1th53/marshal/internal/board/vm"
	"github.com/Zen1th53/marshal/internal/tui/board/layout"
	"github.com/Zen1th53/marshal/internal/usage"
)

// TestLaunchScreensCarryVitals: the launch picker, the opening and the Blocked
// screen keep the vitals row on top, as every other screen does, at the plan's
// two widths; with the vitals drawn elsewhere they paint none and the
// header moves to the top row.
func TestLaunchScreensCarryVitals(t *testing.T) {
	th := NewTheme(ThemeNoColor, true, false)
	w := &Workspace{homeBoard: true}
	w.launch.blockers = []string{blockedPrefix + " this folder is not a Git repository with a first commit. Run git init, then press r."}
	for _, size := range [][2]int{{160, 40}, {100, 30}} {
		cols, rows := size[0], size[1]
		var hits []boardHit
		v := vitalsFixture(th)
		v.hits = &hits
		v.empty = true
		v.project = "proj"
		// The picker asks for a sign-in, so nobody here has room to plan.
		none := v
		none.board.Lanes = nil
		none.health = map[string]string{"claude": "sign-in"}
		none.vitals = vitalsData{quotas: []usage.Quota{{Provider: "claude", Reason: usage.ReasonNotSignedIn}}, read: true, installed: map[string]bool{"claude": true}}
		none.first = firstRunView{rows: firstRunRowsOf([]vm.Worker{{Provider: "claude", Installed: true, FirstRun: "not signed in · run claude once in a terminal and sign in"}, {Provider: "codex"}, {Provider: "agy"}, {Provider: "opencode"}})}
		for _, outside := range []bool{false, true} {
			l := layout.Compute(cols, rows, layout.Home)
			if outside {
				l = layout.Compute(cols, rows+1, layout.Home).WithoutVitals()
			}
			vitals, _ := v.vitalsLine(cols)
			noVitals, _ := none.vitalsLine(cols)
			for name, frame := range map[string][]string{
				"picker":  w.paintPicker(l, th, none),
				"opening": w.paintOpening(l, th, v, 8, false),
				"blocked": w.paintBlocked(l, th, v),
			} {
				top, want := StripANSI(frame[0]), StripANSI(vitals)
				if name == "picker" {
					want = StripANSI(noVitals)
				}
				if !outside {
					if top != want {
						t.Errorf("%s %dx%d: top row\n got %q\nwant %q", name, cols, rows, top, want)
					}
					checkGolden(t, fmt.Sprintf("launch-%s-%dx%d", name, cols, rows), frame)
				} else if strings.Contains(top, "building") || !strings.Contains(strings.ToUpper(top), "MARSHAL") {
					t.Errorf("%s %dx%d with the status line: top row %q", name, cols, rows, top)
				}
			}
		}
	}
}

package console

import (
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/Zen1th53/marshal/internal/board/vm"
	"github.com/Zen1th53/marshal/internal/settingscatalog"
)

// With the editor open the owner puts the segments in an order of their own. The
// countdown to the reset then gets shorter and longer again; the order stays, on
// the line, in the editor and in what is saved.
func TestCustomStatusOrderWhileTheCountdownChangesWidth(t *testing.T) {
	v, b := statusFixture()
	v.Preference.Layout = settingscatalog.StatusLayout("mode", "resets", "plan")
	v.Selected = 1
	for _, key := range []string{"J", "K", "K"} { // down, back, and to the front
		next, handled, _ := v.Update(true, key)
		if !handled {
			t.Fatalf("the editor did not take %q", key)
		}
		v.StatusEditor = next
	}
	saved, selected := slices.Clone(v.Preference.Layout), v.Selected
	if saved[0].ID != "resets" || saved[1].ID != "mode" || selected != 0 {
		t.Fatalf("layout %v, selected %d", saved, selected)
	}
	b.Marshal.WeeklyPct = 40
	widths := map[int]bool{}
	for _, tc := range []struct {
		left time.Duration
		text string
	}{{27 * time.Hour, "1d3h"}, {10*time.Hour + 5*time.Minute, "10h05m"}, {59 * time.Minute, "59m"}, {9 * time.Minute, "9m"}, {51 * time.Hour, "2d3h"}} {
		b.Limits[0].Rows = []vm.LimitRow{{Window: "weekly", PercentLeft: 40, ResetsAt: b.Now.Add(tc.left)}}
		for _, cols := range []int{120, 80, 60} {
			line := statusRow(t, v.RenderLine(b, cols), cols)
			resets, mode := strings.Index(line, tc.text), strings.Index(line, "manual")
			if resets < 0 || mode < resets {
				t.Errorf("%v at %d columns: %q", tc.left, cols, line)
			}
		}
		widths[len(tc.text)] = true
		var panel []string
		for _, row := range v.Panel(b, 120, 37) {
			panel = append(panel, statusSGR.ReplaceAllString(row, ""))
		}
		text, labels := strings.Join(panel, "\n"), vm.StatusLabels()
		at := -1
		for _, id := range []string{"resets", "mode", "plan"} {
			next := strings.Index(text, labels[id])
			if next <= at {
				t.Errorf("%v: the editor shows %q out of order:\n%s", tc.left, labels[id], text)
			}
			at = next
		}
		if !slices.Equal(v.Preference.Layout, saved) || v.Selected != selected || !v.Open {
			t.Fatalf("%v changed the editor: %+v", tc.left, v.StatusEditor)
		}
	}
	if len(widths) < 3 {
		t.Fatalf("the countdown had only the widths %v", widths)
	}
}

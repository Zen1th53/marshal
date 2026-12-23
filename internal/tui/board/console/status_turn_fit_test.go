package console

import (
	"strings"
	"testing"
	"time"

	"github.com/Zen1th53/marshal/internal/board/vm"
	"github.com/Zen1th53/marshal/internal/settingscatalog"
)

// The turn time first loses its first words and then leaves the line. No part
// of it is ever cut in the middle.
func TestStatusTurnTimeShortens(t *testing.T) {
	for _, ascii := range []bool{false, true} {
		v, b := statusFixture()
		v.Preference.Layout = vm.StatusPresets()[3].Layout
		v.ASCII = ascii
		first := 1250 * time.Millisecond
		b.Marshal.Turn = &vm.TurnTime{StartedAt: b.Now.Add(-65 * time.Second), FirstWords: &first}
		dot := " · "
		if ascii {
			dot = " - "
		}
		full, short := "1m 05s"+dot+"first words 1.2s", "1m 05s"
		// 0 is the full time, 1 the short one, 2 none.
		stage := 0
		seen := map[int]bool{}
		for cols := 300; cols > 0; cols-- {
			line := statusRow(t, v.RenderLine(b, cols), cols)
			now := 2
			switch {
			case strings.Contains(line, " "+full+" "):
				now = 0
			case strings.Contains(line, " "+short+" "):
				now = 1
			}
			if now < stage {
				t.Fatalf("ascii %v, %d columns: the time grew again: %q", ascii, cols, line)
			}
			stage = now
			seen[now] = true
			if now != 0 && strings.Contains(line, "first") || now == 2 && strings.Contains(line, "1m") {
				t.Fatalf("ascii %v, %d columns: a cut time: %q", ascii, cols, line)
			}
			if ascii && strings.ContainsFunc(line, func(r rune) bool { return r > 126 }) {
				t.Fatalf("%d columns: not ASCII: %q", cols, line)
			}
		}
		if len(seen) != 3 {
			t.Fatalf("ascii %v: stages seen: %v", ascii, seen)
		}
	}
}

// What the usual widths show: the time in full where it fits, else its short
// form, and none where other elements need the room.
func TestStatusTurnTimeAtUsualWidths(t *testing.T) {
	for _, tc := range []struct {
		cols   int
		layout []string
		want   string
	}{
		{48, []string{"engine", "turn"}, " KEYS  manual ⇄ › codex model › 1m 05s "},
		{48, []string{"mode", "turn"}, " KEYS  manual › 1m 05s · first words 1.2s "},
		{48, []string{"mode", "engine", "turn"}, " KEYS  manual › codex model › 1m 05s "},
		{48, nil, " KEYS  manual › codex › 2/5 › 34% › wk 49% used "},
		{80, []string{"mode", "engine", "path", "turn"}, " KEYS  manual › codex model › src › 1m 05s · first words 1.2s "},
		{80, []string{"mode", "engine", "path", "branch", "ctx", "tokens", "turn"}, " KEYS  manual › codex model › src › topic ?2 › ━━34%━━━━ › 68k tok › 1m 05s "},
		{80, nil, " KEYS  manual › codex model › src › topic ?2 › Team › 2/5 › 34% › wk 49% used "},
		{120, []string{"mode", "engine", "path", "branch", "ctx", "tokens", "turn"}, " KEYS  manual › codex model › src › topic ?2 › ━━34%━━━━ › 68k tok › 1m 05s · first words 1.2s "},
		{120, nil, " KEYS  manual › codex model › src › topic ?2 › Team › 2/5 ██░░░ › ━━34%━━━━ › 68k tok › wk 49% used › 1m 05s "},
	} {
		for _, ascii := range []bool{false, true} {
			v, b := statusFixture()
			v.Preference.Layout = vm.StatusPresets()[3].Layout
			if tc.layout != nil {
				v.Preference.Layout = settingscatalog.StatusLayout(tc.layout...)
			}
			v.ASCII = ascii
			first := 1250 * time.Millisecond
			b.Marshal.Turn = &vm.TurnTime{StartedAt: b.Now.Add(-65 * time.Second), FirstWords: &first}
			want := tc.want
			if ascii {
				want = strings.NewReplacer("›", ">", "·", "-", "⇄", "<>", "━", "-", "█", "#", "░", "-").Replace(want)
			}
			// A key hint may stand at the right end when there is room.
			got := strings.TrimSuffix(statusRow(t, v.RenderLine(b, tc.cols), tc.cols), "? keys ")
			if strings.TrimRight(got, " ") != strings.TrimRight(want, " ") {
				t.Errorf("%d columns, ascii %v, %v:\n got %q\nwant %q", tc.cols, ascii, tc.layout, got, want)
			}
		}
	}
}

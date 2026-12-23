package console

import (
	"strings"
	"testing"
	"time"
	"unicode/utf8"
)

// The machine warning uses only signs that an ASCII terminal has.
func TestMachineWarningInAnASCIITerminal(t *testing.T) {
	warning := AttentionWarning{Reading: "93 °C · 98 %", Reason: "Machine is hot — workers wait…", Suggestion: "Consider 2–3 workers"}
	for _, cols := range []int{40, 60, 100} {
		h := newAttentionHarness()
		h.Sync(nil, time.Time{}, true, warning, h.hooks)
		text := strings.Join(h.Render(ThreadView{Cols: cols, Rows: 21, Plain: true, ASCII: true}), "\n")
		if utf8.RuneCountInString(text) != len(text) {
			t.Errorf("%d columns: signs outside ASCII in\n%s", cols, text)
		}
		if flat := strings.Join(strings.Fields(text), " "); !strings.Contains(flat, "93 C - 98 %") || !strings.Contains(flat, "workers wait...") || !strings.Contains(flat, "2-3 workers") {
			t.Errorf("%d columns: the warning reads\n%s", cols, text)
		}
	}
}

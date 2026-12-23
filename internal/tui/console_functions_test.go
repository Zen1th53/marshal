//go:build linux

package tui

import (
	"strings"
	"testing"
)

// Ctrl+K and ? are one short list each in the Console's frame, also while a
// question waits, and a click reaches the row it is drawn on.
func TestConsoleListsInFrame(t *testing.T) {
	w := consoleStatusWorkspace(t)
	c := mountPanelConsole(t, w, "owner")
	for _, waits := range []bool{false, true} {
		if waits {
			dvInbox(w, "one.example")
		}
		for _, size := range [][2]int{{80, 24}, {120, 40}} {
			cols, rows := size[0], size[1]
			w.frameLinesFull(cols, rows)
			if !c.keys {
				statusPress(t, w, "\t")
			}
			statusPress(t, w, "\x0b")
			frame, _, _ := w.frameLinesFull(cols, rows)
			text := consolePanelsText(frame)
			if !strings.Contains(text, "Functions") || !strings.Contains(text, "Switch to Auto") || strings.Contains(text, "ACTIONS") ||
				len(w.palette.filtered) > 14 || !strings.HasPrefix(StripANSI(frame[rows-1]), " KEYS ") {
				t.Fatalf("Functions at %dx%d, waiting %v\n%s", cols, rows, waits, text)
			}
			for _, line := range frame {
				if VisibleLen(line) != cols {
					t.Fatalf("width %d at %d: %q", VisibleLen(line), cols, line)
				}
			}
			statusPress(t, w, "j")
			if w.palette.Selected() != 1 {
				t.Fatal("j did not move")
			}
			row, col := cellOf(t, w, cols, rows, "Keys and commands", 0)
			if row > 0 {
				click(w, row, col)
				if got := w.palette.filtered[w.palette.Selected()].Title; got != "Keys and commands" {
					t.Fatal("click selected", got)
				}
			}
			statusPress(t, w, "\x1b", "?")
			frame, _, _ = w.frameLinesFull(cols, rows)
			if text = consolePanelsText(frame); !w.boardHelp.Load() || !strings.Contains(text, "Keys") ||
				!strings.Contains(text, "switch between typing and keys") || strings.Contains(text, "MOUSE") {
				t.Fatalf("Keys at %dx%d, waiting %v\n%s", cols, rows, waits, text)
			}
			statusPress(t, w, "\x1b")
		}
	}
}

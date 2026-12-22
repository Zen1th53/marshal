package tui

import (
	"strings"
	"testing"
	"time"
)

// TestDockFocusMarkerSaysWhereKeysGo: the active side's title says KEYS HERE
// and the other says how to get the keyboard, in both glyph sets, and both
// take the same cells so the title and the [m] click do not move with focus.
func TestDockFocusMarkerSaysWhereKeysGo(t *testing.T) {
	for _, unicode := range []bool{true, false} {
		on, off := dockFocusMarker(true, unicode), dockFocusMarker(false, unicode)
		if !strings.Contains(on, "KEYS HERE") || !strings.Contains(off, "F11 to type") {
			t.Fatalf("unicode=%v: active %q, inactive %q", unicode, on, off)
		}
		if VisibleLen(on) != dockMarkerW || VisibleLen(off) != dockMarkerW {
			t.Fatalf("unicode=%v: marker widths %d and %d, want %d", unicode, VisibleLen(on), VisibleLen(off), dockMarkerW)
		}
		if !unicode && (strings.ContainsAny(on, "▶") || strings.ContainsAny(off, "▶")) {
			t.Fatalf("ASCII marker has a non-ASCII glyph: %q %q", on, off)
		}
	}
}

// TestBoardFooterSaysKeysGoToChat: while the chat has the keyboard the
// Board's key hints give way to a line saying so.
func TestBoardFooterSaysKeysGoToChat(t *testing.T) {
	v := boardVisual{theme: NewTheme(ThemeDefault, true, true), hints: []string{"home.chat", "marshal.say"}}
	if line, _ := v.footerSpans(100); strings.Contains(line, "keys go to the chat") {
		t.Fatalf("Board has the keys but the footer says otherwise: %q", line)
	}
	v.chatKeys = true
	line, spans := v.footerSpans(100)
	if !strings.Contains(line, "keys go to the chat") || !strings.Contains(line, "F11 for the Board") || len(spans) != 0 {
		t.Fatalf("footer while the chat has the keys: %q", line)
	}
	if VisibleLen(line) != 100 {
		t.Fatalf("footer is %d cells, want 100", VisibleLen(line))
	}
}

// TestBoardHomeSaysKeysGoToChat: the Board's home draws its own key bar, and
// it too gives way while the docked chat has the keyboard.
func TestBoardHomeSaysKeysGoToChat(t *testing.T) {
	w := emptyBoardWorkspace(t)
	defer w.Close()
	v := boardVisual{theme: NewTheme(ThemeNoColor, true, true), now: time.Now()}
	if got := strings.Join(w.paintHome(v, 120, 40), "\n"); strings.Contains(got, "keys go to the chat") || !strings.Contains(got, "s say") {
		t.Fatalf("home with the Board focused:\n%s", got)
	}
	v.docked, v.chatKeys = true, true
	got := strings.Join(w.paintHome(v, 120, 40), "\n")
	if !strings.Contains(got, "keys go to the chat — F11 for the Board") || strings.Contains(got, "s say") {
		t.Fatalf("home while the chat has the keys:\n%s", got)
	}
}

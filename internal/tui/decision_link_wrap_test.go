package tui

import (
	"strings"
	"testing"
)

// A link the owner must copy is wrapped, never cut with an ellipsis.
func TestHardWrapKeepsEveryCharacterOfALongLink(t *testing.T) {
	link := "http://127.0.0.1:43211/board?t=" + strings.Repeat("abcdef0123456789", 8) + "#architecture/r=7"
	pieces := hardWrap("Review link: "+link, 40)
	if len(pieces) < 3 {
		t.Fatalf("a long link must wrap onto several lines: %q", pieces)
	}
	for _, p := range pieces {
		if VisibleLen(p) > 40 || strings.Contains(p, "…") {
			t.Fatalf("piece too wide or truncated: %q", p)
		}
	}
	if got := strings.Join(pieces, ""); got != "Review link: "+link {
		t.Fatalf("wrapping lost characters: %q", got)
	}
	if got := hardWrap("short", 40); len(got) != 1 || got[0] != "short" {
		t.Fatalf("short text must stay whole: %q", got)
	}
}

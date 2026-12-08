package tui

import (
	"strings"
	"testing"
)

func TestMarshalTypoSuggestionBoundsInput(t *testing.T) {
	for _, tc := range []struct{ word, want string }{
		{strings.Repeat("世", 1<<16), ""},
		{"stauts", "status"},
		{"arCH", "architecture"},
	} {
		if got := marshalTypoSuggestion(tc.word); got != tc.want {
			t.Errorf("input of %d bytes: suggestion = %q, want %q", len(tc.word), got, tc.want)
		}
	}
}

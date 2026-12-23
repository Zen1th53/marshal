package tui

import "testing"

// A badge has the mark of the shared table for its state, in both forms.
func TestBadgeMarks(t *testing.T) {
	for state, want := range map[string][2]string{
		"success": {"✓", "+"}, "DONE": {"✓", "+"},
		"PENDING": {"○", "o"}, "IDLE": {"○", "o"}, "WAITING": {"○", "o"},
		"THINKING": {"●", "*"}, "EXECUTING": {"●", "*"},
		"FAILED": {"▲", "x"}, "CANCELLED": {"■", "#"}, "WARNING": {"!", "!"},
		"UNKNOWN": {"?", "?"}, "NOT_RUN": {"?", "?"},
	} {
		word := map[string]string{"success": "SUCCESS"}[state]
		if word == "" {
			word = state
		}
		for i, unicode := range []bool{true, false} {
			if got := NewTheme(ThemeNoColor, unicode, true).RenderBadge(state); got != want[i]+" "+word {
				t.Errorf("%s, unicode %v: %q", state, unicode, got)
			}
		}
	}
	if got := NewTheme(ThemeNoColor, true, true).RenderBadge("synthetic"); got != "SYNTHETIC" {
		t.Errorf("a word without a mark: %q", got)
	}
}

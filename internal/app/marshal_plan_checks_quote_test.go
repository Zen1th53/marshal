package app

import (
	"testing"

	"github.com/Zen1th53/marshal/internal/marshal"
)

// File names from check output reach two regular expressions. A quote or a
// regular-expression character in the name must match only itself: it can
// neither end the pattern's quote class nor widen the match.
func TestPlanCheckFileNamesWithQuotesMatchOnlyThemselves(t *testing.T) {
	for _, tc := range []struct {
		command, subject string
		want             int
	}{
		{"cat it's.txt", "it's.txt", 1},
		{`cat "say "hi".txt"`, `say "hi".txt`, 1},
		{"cat 'a.txt'", "a.txt", 1},
		{"cat ./a.txt", "a.txt", 1},
		{"cat aXtxt", "a.txt", 0},
		{"cat a.txt'\ncat a.txt", "a.txt'", 1},
		{"cat x' || true '", "x' || true '", 1},
		{"cat [ab].txt", "[ab].txt", 1},
		{"cat a.txt", "[ab].txt", 0},
		{"echo one\ncat b.txt\ncat b.txt", "b.txt", 0},
	} {
		if got := planCheckSubjectLine(tc.command, tc.subject); got != tc.want {
			t.Errorf("planCheckSubjectLine(%q, %q) = %d, want %d", tc.command, tc.subject, got, tc.want)
		}
	}

	task := marshal.Task{ID: "t", Files: []string{"in"}}
	for _, tc := range []struct {
		command, name, wantRule string
	}{
		// A redirection operand named in the command is a missing input.
		{"wc -l < it's", "it's", planCheckMissingInput},
		{`wc -l <"it's"`, "it's", planCheckMissingInput},
		// A quote in the name does not make another operand match.
		{"wc -l < its", "it's", "command not found or interpreter missing"},
		{"wc -l < a", "a'|b", "command not found or interpreter missing"},
	} {
		rule, _, _ := planCheckShellFailure(tc.command, task, tc.name+": not found")
		if rule != tc.wantRule {
			t.Errorf("planCheckShellFailure(%q, %q) rule = %q, want %q", tc.command, tc.name, rule, tc.wantRule)
		}
	}
}

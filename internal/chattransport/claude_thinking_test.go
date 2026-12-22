package chattransport

import (
	"slices"
	"testing"
)

func TestClaudeThinkingArgs(t *testing.T) {
	want := []string{"--thinking=adaptive", "--thinking-display=summarized"}
	for name, c := range map[string]struct {
		version version
		session Session
		want    []string
	}{
		"known version":     {version{2, 1, 354}, Session{Args: []string{"--model", "x"}, Env: []string{"MAX_THINKING_TOKENS="}}, want},
		"older version":     {version{2, 1, 308}, Session{}, nil},
		"unreadable":        {version{}, Session{}, nil},
		"decided by a flag": {version{2, 1, 354}, Session{Args: []string{"--thinking", "disabled"}}, nil},
		"decided outside":   {version{2, 1, 354}, Session{Env: []string{"MAX_THINKING_TOKENS=0"}}, nil},
	} {
		if got := claudeThinkingArgs(c.version, c.session); !slices.Equal(got, c.want) {
			t.Errorf("%s: %q", name, got)
		}
	}
}

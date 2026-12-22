package tui

import (
	"slices"
	"strings"
	"testing"
)

// The environment decides for a real terminal, from NewScreen to the bytes.
func TestNewScreenOnATerminalFollowsTheEnvironment(t *testing.T) {
	for _, tc := range []struct {
		name, program, version string
		want                   string
	}{
		{"older tmux", "tmux", "3.4", fullFrameBytes},
		{"tmux with the mode", "tmux", "3.7b", synchronizedBegin + fullFrameBytes + synchronizedEnd},
	} {
		t.Run(tc.name, func(t *testing.T) {
			_, slave := openPTY(t)
			t.Setenv("STY", "")
			t.Setenv("ZELLIJ", "")
			t.Setenv("TMUX", "/tmp/not-a-server,1,0")
			t.Setenv("TERM", "tmux-256color")
			t.Setenv("TERM_PROGRAM", tc.program)
			t.Setenv("TERM_PROGRAM_VERSION", tc.version)
			terminal := NewTerminal(strings.NewReader(""), slave)
			out := &frameWriter{}
			terminal.out = out
			s := NewScreen(terminal)
			s.Render([]string{"one", "two"}, 20, 2, 2, 3)
			s.Render([]string{"one", "new"}, 20, 2, 2, 3)
			if got := out.take(); !slices.Equal(got, []string{tc.want, diffFrameBytes}) {
				t.Fatalf("wrote %q, want %q and then %q", got, tc.want, diffFrameBytes)
			}
		})
	}
}

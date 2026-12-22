package tui

import (
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
)

// frameWriter keeps every write apart and can cut one short.
type frameWriter struct {
	writes []string
	fail   bool
}

func (f *frameWriter) Write(p []byte) (int, error) {
	if f.fail {
		n := len(p) / 2
		f.writes = append(f.writes, string(p[:n]))
		return n, errors.New("terminal stalled")
	}
	f.writes = append(f.writes, string(p))
	return len(p), nil
}

func (f *frameWriter) take() []string {
	writes := f.writes
	f.writes = nil
	return writes
}

const (
	fullFrameBytes = "\x1b[?25l\x1b[2J\x1b[H\x1b[1;1Hone\x1b[K\x1b[2;1Htwo\x1b[K\x1b[2;3H\x1b[?25h"
	diffFrameBytes = "\x1b[?25l\x1b[2;1Hnew\x1b[K\x1b[2;3H\x1b[?25h"
)

func TestScreenFrameBytes(t *testing.T) {
	for _, tc := range []struct {
		name       string
		sync       bool
		begin, end string
	}{
		{"unsupported terminal", false, "", ""},
		{"synchronized", true, "\x1b[?2026h", "\x1b[?2026l"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			out := &frameWriter{}
			s := &Screen{term: &Terminal{out: out}, sync: tc.sync}
			expect := func(step string, want ...string) {
				t.Helper()
				if got := out.take(); !slices.Equal(got, want) {
					t.Fatalf("%s: wrote %q, want %q", step, got, want)
				}
			}
			s.Render([]string{"one", "two"}, 20, 2, 2, 3)
			expect("full frame", tc.begin+fullFrameBytes+tc.end)
			s.Render([]string{"one", "two"}, 20, 2, 2, 3)
			expect("unchanged frame")
			s.Render([]string{"one", "new"}, 20, 2, 2, 3)
			expect("changed row", tc.begin+diffFrameBytes+tc.end)
			s.Render([]string{"one", "new"}, 20, 2, 1, 1)
			expect("cursor move", tc.begin+"\x1b[?25l\x1b[1;1H\x1b[?25h"+tc.end)
		})
	}
}

// tmux redraws the whole pane at the end of a synchronized frame, so a change
// of one row goes out as before and only larger ones are synchronized.
func TestScreenInTmuxSynchronizesOnlyLargerFrames(t *testing.T) {
	out := &frameWriter{}
	s := &Screen{term: &Terminal{out: out}, sync: true, syncTmux: true}
	for _, step := range []struct {
		name     string
		lines    []string
		row, col int
		want     string
	}{
		{"full frame", []string{"one", "two"}, 2, 3, synchronizedBegin + fullFrameBytes + synchronizedEnd},
		{"one row", []string{"one", "new"}, 2, 3, diffFrameBytes},
		{"cursor move", []string{"one", "new"}, 1, 1, "\x1b[?25l\x1b[1;1H\x1b[?25h"},
		{"two rows", []string{"a", "b"}, 1, 1, "\x1b[?2026h\x1b[?25l\x1b[1;1Ha\x1b[K\x1b[2;1Hb\x1b[K\x1b[1;1H\x1b[?25h\x1b[?2026l"},
	} {
		s.Render(step.lines, 20, 2, step.row, step.col)
		if got := out.take(); !slices.Equal(got, []string{step.want}) {
			t.Fatalf("%s: wrote %q, want %q", step.name, got, step.want)
		}
	}
	out.fail = true
	s.Render([]string{"a", "c"}, 20, 2, 1, 1)
	out.take()
	out.fail = false
	s.Render([]string{"one", "two"}, 20, 2, 2, 3)
	if got, want := out.take(), []string{synchronizedBegin + fullFrameBytes + synchronizedEnd}; !slices.Equal(got, want) {
		t.Fatalf("after a cut row wrote %q, want %q", got, want)
	}
}

func TestScreenClockTickIsOneSynchronizedFrame(t *testing.T) {
	out := &frameWriter{}
	s := &Screen{term: &Terminal{out: out}, sync: true}
	now := time.Unix(100, 0).UTC()
	s.clock = newHeaderClock(now, time.Second, func(now time.Time) string { return now.Format("15:04:05") })
	s.Render([]string{s.clock.line, "body"}, 20, 2, 2, 1)
	out.take()
	s.tickClock(now)
	if got := out.take(); len(got) != 0 {
		t.Fatalf("an unchanged clock wrote %q", got)
	}
	s.tickClock(now.Add(time.Second))
	want := []string{"\x1b[?2026h\x1b[?25l\x1b[1;1H00:01:41\x1b[K\x1b[2;1H\x1b[?25h\x1b[?2026l"}
	if got := out.take(); !slices.Equal(got, want) {
		t.Fatalf("clock tick wrote %q, want %q", got, want)
	}
}

// A frame cut short may leave the mode open: the next one repaints every row
// and ends with the closing marker.
func TestScreenRepaintsAfterACutSynchronizedFrame(t *testing.T) {
	out := &frameWriter{fail: true}
	s := &Screen{term: &Terminal{out: out}, sync: true}
	lines := []string{"one", "two"}
	s.Render(lines, 20, 2, 2, 3)
	if got := out.take(); len(got) != 1 || strings.Contains(got[0], synchronizedEnd) {
		t.Fatalf("the cut frame wrote %q", got)
	}
	out.fail = false
	s.Render(lines, 20, 2, 2, 3)
	if got, want := out.take(), []string{synchronizedBegin + fullFrameBytes + synchronizedEnd}; !slices.Equal(got, want) {
		t.Fatalf("after a cut frame wrote %q, want %q", got, want)
	}
}

func TestSynchronizedOutputDetection(t *testing.T) {
	tmux := func(version string, more ...string) []string {
		return append([]string{"TMUX=/tmp/tmux-1/default,1,0", "TERM=tmux-256color", "TERM_PROGRAM=tmux", "TERM_PROGRAM_VERSION=" + version}, more...)
	}
	for _, tc := range []struct {
		name string
		env  []string
		want bool
	}{
		{"nothing known", nil, false},
		{"plain xterm", []string{"TERM=xterm-256color"}, false},
		{"dumb", []string{"TERM=dumb"}, false},
		{"Apple Terminal", []string{"TERM=xterm-256color", "TERM_PROGRAM=Apple_Terminal"}, false},
		{"iTerm2", []string{"TERM=xterm-256color", "TERM_PROGRAM=iTerm.app"}, true},
		{"WezTerm", []string{"TERM=xterm-256color", "TERM_PROGRAM=WezTerm"}, true},
		{"Ghostty", []string{"TERM_PROGRAM=ghostty"}, true},
		{"Ghostty over SSH", []string{"TERM=xterm-ghostty"}, true},
		{"VS Code", []string{"TERM_PROGRAM=vscode"}, true},
		{"kitty", []string{"TERM=xterm-kitty"}, true},
		{"Alacritty", []string{"TERM=alacritty"}, true},

		{"tmux 3.3a", tmux("3.3a"), false},
		{"tmux 3.4", tmux("3.4"), false},
		{"tmux 3.6b", tmux("3.6b"), false},
		{"tmux 3.7", tmux("3.7"), false},
		{"tmux 3.7a", tmux("3.7a"), false},
		{"tmux 3.7b", tmux("3.7b"), true},
		{"tmux 3.8", tmux("3.8"), true},
		{"tmux 3.10", tmux("3.10"), true},
		{"tmux 4.0", tmux("4.0"), true},
		{"tmux development build", tmux("next-3.8"), false},
		{"tmux release candidate", tmux("3.8-rc"), false},
		{"tmux without a version", tmux(""), false},
		{"tmux inside a supporting terminal", tmux("3.4", "KITTY_WINDOW_ID=1"), false},
		{"tmux with a foreign program", []string{"TMUX=/tmp/tmux-1/default,1,0", "TERM=xterm-kitty", "TERM_PROGRAM=WezTerm", "TERM_PROGRAM_VERSION=20260101"}, false},
		{"old tmux without TMUX", []string{"TERM=tmux-256color", "TERM_PROGRAM=tmux", "TERM_PROGRAM_VERSION=3.4"}, false},
		{"screen", []string{"TERM=screen.xterm-256color", "STY=1.pts-0", "TERM_PROGRAM=iTerm.app"}, false},
		{"screen's TERM alone", []string{"TERM=screen-256color"}, false},
		{"tmux inside screen", tmux("3.7b", "STY=1.pts-0"), false},
		{"Zellij", []string{"ZELLIJ=0", "TERM_PROGRAM=WezTerm"}, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			getenv := func(key string) string {
				for _, entry := range tc.env {
					if value, ok := strings.CutPrefix(entry, key+"="); ok {
						return value
					}
				}
				return ""
			}
			if got := synchronizedOutput(getenv); got != tc.want {
				t.Fatalf("synchronizedOutput = %v, want %v for %q", got, tc.want, tc.env)
			}
		})
	}
}

// Output that is not a terminal never gets the mode, whatever the environment
// says about the terminal Marshal was started from.
func TestNewScreenNeedsATerminal(t *testing.T) {
	for _, key := range []string{"TMUX", "STY", "ZELLIJ", "TERM_PROGRAM_VERSION"} {
		t.Setenv(key, "")
	}
	t.Setenv("TERM", "xterm-kitty")
	t.Setenv("TERM_PROGRAM", "")
	if !synchronizedOutput(os.Getenv) {
		t.Fatal("the environment must name a supporting terminal for this test")
	}
	file, err := os.Create(filepath.Join(t.TempDir(), "out"))
	if err != nil {
		t.Fatal(err)
	}
	defer file.Close()
	if NewScreen(nil).sync || NewScreen(NewTerminal(strings.NewReader(""), &strings.Builder{})).sync ||
		NewScreen(NewTerminal(strings.NewReader(""), file)).sync {
		t.Fatal("output that is not a terminal is synchronized")
	}
}

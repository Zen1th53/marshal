//go:build linux || darwin

package ptyharness

import (
	"slices"
	"strings"
	"testing"
)

func TestScreen(t *testing.T) {
	const lines = "1\r\n2\r\n3\r\n4"
	for name, tc := range map[string]struct{ in, want string }{
		"text and cursor":            {"ab\r\ncd\x1b[1;5Hx\x1b[4;1Hend", "ab  x|cd||end"},
		"cursor back and column":     {"abcdef\x1b[3D!\x1b[Gz\x1b[2dv", "zbc!ef| v||"},
		"tab and backspace":          {"a\tb\bc", "a       c|||"},
		"erase to the end":           {"abcdef\x1b[3G\x1b[K", "ab|||"},
		"erase from the start":       {"abcdef\x1b[3G\x1b[1K", "   def|||"},
		"delete characters":          {"abcdef\x1b[3G\x1b[2P", "abef|||"},
		"insert characters":          {"abcdef\x1b[3G\x1b[2@", "ab  cdef|||"},
		"erase characters":           {"abcdef\x1b[3G\x1b[2X", "ab  ef|||"},
		"erase below":                {lines + "\x1b[2;1H\x1b[J", "1|||"},
		"erase above":                {lines + "\x1b[2;1H\x1b[1J", "||3|4"},
		"insert a row":               {lines + "\x1b[2;1H\x1b[L", "1||2|3"},
		"delete a row":               {lines + "\x1b[2;1H\x1b[M", "1|3|4|"},
		"scroll off the top":         {lines + "\r\n5", "2|3|4|5"},
		"scroll inside a region":     {lines + "\x1b[2;3r\x1b[3;1H\n", "1|3||4"},
		"scroll back in a region":    {lines + "\x1b[2;3r\x1b[2;1H\x1bM", "1||2|4"},
		"wrap past the edge":         {"0123456789abc", "0123456789|abc||"},
		"a full row does not wrap":   {"0123456789\r\nabc", "0123456789|abc||"},
		"wrapping switched off":      {"\x1b[?7l0123456789abc", "012345678c|||"},
		"wide character":             {"漢x\x1b[1;3Hy", "漢y|||"},
		"half a wide character":      {"漢x\x1b[1;2Hy", " yx|||"},
		"wide character at the edge": {"123456789漢", "123456789|漢||"},
		"combining character":        {"e\u0301x", "e\u0301x|||"},
		"saved cursor":               {"ab\x1b7\x1b[4;4Hz\x1b8c", "abc|||   z"},
		"alternate screen":           {"sh\x1b[?1049h\x1b[Hboard\x1b[?1049l$", "sh$|||"},
		"control strings are hidden": {"a\x1b]52;c;SGk=\x07b\x1b]0;title\x1b\\c\x1bPq#0\x1b\\d\x1b[?2004h\x1b[>4;1me\x1b(Bf", "abcdef|||"},
	} {
		t.Run(name, func(t *testing.T) {
			whole := newScreen(10, 4, func(string) {})
			whole.feed([]byte(tc.in))
			if got := strings.ReplaceAll(whole.text(), "\n", "|"); got != tc.want {
				t.Fatalf("screen %q, want %q", got, tc.want)
			}
			// Output arrives cut anywhere, also inside a character.
			pieces := newScreen(10, 4, func(string) {})
			for _, b := range []byte(tc.in) {
				pieces.feed([]byte{b})
			}
			if got := strings.ReplaceAll(pieces.text(), "\n", "|"); got != tc.want {
				t.Fatalf("byte by byte %q, want %q", got, tc.want)
			}
		})
	}
}

func TestScreenColours(t *testing.T) {
	s := newScreen(12, 2, func(string) {})
	s.feed([]byte("\x1b[1;31ma\x1b[22mb\x1b[38;5;200;48;2;9;8;7mc\x1b[md\x1b[4:3;97me\x1b[24;39mf\x1b[38:2::1:2:3;7mg\x1b[0;44m\x1b[K"))
	want := []Cell{
		{Text: "a", Foreground: "1", Bold: true},
		{Text: "b", Foreground: "1"},
		{Text: "c", Foreground: "200", Background: "9;8;7"},
		{Text: "d"},
		{Text: "e", Foreground: "15", Underline: true},
		{Text: "f"},
		{Text: "g", Foreground: "1;2;3", Inverse: true},
		{Text: " ", Background: "4"},
	}
	if got := s.grid[0][:len(want)]; !slices.Equal(got, want) {
		t.Fatalf("cells\n%+v\nwant\n%+v", got, want)
	}
}

func TestScreenAnswersQueries(t *testing.T) {
	var said []string
	s := newScreen(10, 4, func(answer string) { said = append(said, answer) })
	s.feed([]byte("ab\x1b[6n\x1b[c\x1b[5n"))
	if want := []string{"\x1b[1;3R", "\x1b[?1;2c", "\x1b[0n"}; !slices.Equal(said, want) {
		t.Fatalf("answers %q, want %q", said, want)
	}
}

func TestScreenResizeKeepsRowsNearTheCursor(t *testing.T) {
	s := newScreen(10, 4, func(string) {})
	s.feed([]byte("1\r\n2\r\n3\r\n4"))
	for _, step := range []struct {
		rows int
		want string
	}{{2, "3|4"}, {3, "3|4|"}} {
		s.resize(5, step.rows)
		if got := strings.ReplaceAll(s.text(), "\n", "|"); got != step.want {
			t.Fatalf("%d rows: %q, want %q", step.rows, got, step.want)
		}
	}
}

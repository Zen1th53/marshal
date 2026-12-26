package device

import "testing"

func TestGround(t *testing.T) {
	for in, want := range map[string]struct {
		event Event
		n     int
	}{
		"\x1b]11;rgb:ffff/ffff/f0f0\x07x":      {Event{Kind: Ground, Light: true}, 24},
		"\x1b]11;rgb:1e/1e/2e\x1b\\x":          {Event{Kind: Ground}, 19},
		"\x1b]11;rgba:0000/0000/0000/ffff\x07": {Event{Kind: Ground}, 30},
		"\x1b]11;rgb:ffff/ff":                  {Event{}, 0},
		"\x1b]11;rgb:1/1/1\x1b":                {Event{}, 0},
		"\x1b]":                                {Event{}, 0},
		"\x1b]x":                               {Event{Kind: Escape}, 1},
		"\x1b]11;nonsense\x07":                 {Event{}, 14},
		"\x1b]11;rgb://\x07":                   {Event{}, 12},
	} {
		if e, n := parse([]byte(in)); e != want.event || n != want.n {
			t.Errorf("%q: %+v and %d, not %+v", in, e, n, want)
		}
	}
}

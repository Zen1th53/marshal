package setup

import "testing"

func TestLine(t *testing.T) {
	t.Log("this build:", Line(Version()))
	for _, c := range []struct{ number, commit, date, want string }{
		{"dev", "", "", "dev"},
		{"dev", "0123456789abcdef", "", "dev, commit 012345678"},
		{"v1.2.3", "0123456789abcdef", "2026-01-02T05:04:05+02:00", "v1.2.3, commit 012345678, built 2 January 2026, 03:04 UTC"},
	} {
		if got := Line(c.number, c.commit, c.date); got != c.want {
			t.Errorf("got %q, want %q", got, c.want)
		}
	}
}

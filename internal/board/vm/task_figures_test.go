package vm

import "testing"

func TestTaskFiguresLine(t *testing.T) {
	n := func(v int64) *int64 { return &v }
	i := func(v int) *int { return &v }
	for want, f := range map[string]TaskFigures{
		"3m 10s · 4 files +80 −12 · 6.2k tokens · 33 tok/s": {n(190_000), n(6200), n(187_900), i(4), i(80), i(12)},
		// Codex: no model time, so no speed from the time of the process.
		"3m 10s · 1 file +1 −0 · 820 tokens": {DurationMs: n(190_000), OutputTokens: n(820), Files: i(1), Added: i(1), Removed: i(0)},
		"0 files +0 −0":                      {Files: i(0), Added: i(0), Removed: i(0)},
		"1h 2m · 1M tokens":                  {DurationMs: n(3_725_000), OutputTokens: n(999_960)},
		"":                                   {},
	} {
		if got := f.Line(); got != want {
			t.Errorf("line = %q, want %q", got, want)
		}
	}
}

package vm

import "testing"

// Every state word of Marshal's records has its mark. What is not known is
// unknown, never done.
func TestMarkOfEveryStateWord(t *testing.T) {
	for want, words := range map[Mark][]string{
		MarkQueued:      {"queued", "todo", "pending", "waiting"},
		MarkRunning:     {"running", "streaming", "current", "working", " Running "},
		MarkDone:        {"done", "complete", "completed", "DONE"},
		MarkFailed:      {"failed", "refused", "timed out"},
		MarkNeedsYou:    {"needs you", "needs-you"},
		MarkStopped:     {"stopped", "stopped by owner", "cancelled", "canceled"},
		MarkInterrupted: {"interrupted"},
		MarkUnknown:     {"", "unknown", "skipped", "synthetic", "done?"},
	} {
		for _, word := range words {
			if got := MarkOf(word); got != want {
				t.Errorf("%q: %+v, want %+v", word, got, want)
			}
		}
	}
	for _, m := range Marks() {
		if m.Sign(false) != m.Glyph || m.Sign(true) != m.ASCII || len(m.ASCII) != 1 || m.Word == "" {
			t.Errorf("%+v is not a whole mark", m)
		}
	}
}

func TestContextPercentRoundsToTheNearest(t *testing.T) {
	for _, c := range []struct {
		used, size int64
		want       int
	}{
		{0, 1000, 0}, {-1, 1000, 0}, {100, 0, 0}, {100, -1, 0},
		{4, 1000, 0}, {5, 1000, 1}, {424, 1000, 42}, {425, 1000, 43}, {994, 1000, 99}, {995, 1000, 100},
		{1000, 1000, 100}, {3000, 1000, 100},
	} {
		if got := ContextPercent(c.used, c.size); got != c.want {
			t.Errorf("%d of %d: %d, want %d", c.used, c.size, got, c.want)
		}
	}
}

func TestTokenSplitSaysOnlyWhatIsKnown(t *testing.T) {
	n := func(v int64) *int64 { return &v }
	for _, c := range []struct {
		split TokenSplit
		want  string
	}{
		{TokenSplit{}, ""},
		{TokenSplit{Output: n(0)}, ""}, // half of a count says nothing,
		{TokenSplit{Input: n(4000), Output: n(6200)}, "in 4k · out 6.2k"},
		{TokenSplit{Input: n(812), CacheRead: n(30000), CacheWrite: n(2000), Output: n(6)}, "in 812 · cache 32k · out 6"},
		{TokenSplit{Input: n(1), CacheWrite: n(2000)}, "in 1 · cache 2k"},
	} {
		if got := TokenSplitText(c.split); got != c.want {
			t.Errorf("%q, want %q", got, c.want)
		}
	}
}

package usage

import (
	"testing"
	"time"
)

// A per-family reading that reports only the spent Claude and GPT group says
// nothing about the Gemini group Marshal would use: that group is unknown,
// never 0%, so agy is not out of limit. The group that is reported and spent
// is still read as spent for a model that runs on it.
func TestMissingGeminiReadingIsUnknownNotZero(t *testing.T) {
	now := time.Now()
	reset := now.Add(96 * time.Hour)
	q := Quota{Provider: "agy", Known: true, AsOf: now, Windows: []Window{
		{Label: "Claude and GPT wk", LeftPercent: 0, ResetsAt: reset},
		{Label: "Claude and GPT 5h", LeftPercent: 40, ResetsAt: reset},
	}}
	if worst, ok := q.BindingAt(now); !ok || worst.LeftPercent != 0 {
		t.Fatalf("worst window = %+v, %v; the fixture needs a spent reported group", worst, ok)
	}
	if left, known := q.UsedLeft("", now); known {
		t.Fatalf("the unreported Gemini group read as %d%% left, known; want unknown", left)
	}
	if left, known := q.UsedLeft("gemini-4-neon-high", now); known {
		t.Fatalf("a Gemini model's unreported group read as %d%% left, known; want unknown", left)
	}
	if q.OutOfLimit("", now) || q.OutOfLimit("gemini-4-neon-high", now) {
		t.Fatal("agy is out of limit on a group its reading does not report")
	}
	if left, known := q.UsedLeft("claude-opus-5-5-high", now); !known || left != 0 || !q.OutOfLimit("claude-opus-5-5-high", now) {
		t.Fatalf("the reported spent group read as %d, %v; want 0, known", left, known)
	}
}

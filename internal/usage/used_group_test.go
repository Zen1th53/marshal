package usage

import (
	"testing"
	"time"
)

// A provider is out of limit only when the model group Marshal would use on
// it is spent: agy with Gemini at 36% is usable although its Claude and GPT
// group is at 0%, and it is out of limit once the Gemini group is spent.
func TestProviderIsOutOfLimitOnlyWhenItsUsedModelGroupIsSpent(t *testing.T) {
	now := time.Now()
	reset := now.Add(96 * time.Hour)
	agy := func(gemini float64) Quota {
		return Quota{Provider: "agy", Known: true, AsOf: now, Windows: []Window{
			{Label: "Gemini wk", LeftPercent: gemini, ResetsAt: reset},
			{Label: "Gemini 5h", LeftPercent: 100, ResetsAt: reset},
			{Label: "Claude and GPT wk", LeftPercent: 0, ResetsAt: reset},
			{Label: "Claude and GPT 5h", LeftPercent: 40, ResetsAt: reset},
		}}
	}

	q := agy(36)
	// The provider's worst window is the spent group Marshal does not run.
	if worst, ok := q.BindingAt(now); !ok || worst.LeftPercent != 0 {
		t.Fatalf("worst window = %+v, %v; the fixture needs a spent group", worst, ok)
	}
	if got := UsedModel("agy", ""); got != MarshalFamilyModel("agy") || got == "" {
		t.Fatalf("used model on agy with none known = %q; want the Marshal family's model", got)
	}
	if left, known := q.UsedLeft("", now); !known || left != 36 {
		t.Fatalf("agy used group left = %d, %v; want the Gemini group's 36", left, known)
	}
	if q.OutOfLimit("", now) {
		t.Fatal("agy is out of limit although the group Marshal would use has 36% left")
	}
	if left, known := q.UsedLeft("gemini-4-neon-high", now); !known || left != 36 {
		t.Fatalf("a Gemini model's group left = %d, %v; want 36", left, known)
	}
	// A task that would run on the spent group is out of limit on agy.
	if left, known := q.UsedLeft("claude-opus-5-5-high", now); !known || left != 0 || !q.OutOfLimit("claude-opus-5-5-high", now) {
		t.Fatalf("a Claude model's group left = %d, %v; want the spent group", left, known)
	}

	// The used group spent: out of limit.
	spent := agy(0)
	if left, known := spent.UsedLeft("", now); !known || left != 0 || !spent.OutOfLimit("", now) {
		t.Fatalf("agy with its Gemini group spent: left = %d, %v; want out of limit", left, known)
	}

	// The used group's windows have all reset: fully available, and
	// another group's 0% does not stand in for it.
	past := now.Add(-time.Minute)
	resetGroup := Quota{Provider: "agy", Known: true, AsOf: now, Windows: []Window{
		{Label: "Gemini wk", LeftPercent: 0, ResetsAt: past},
		{Label: "Claude and GPT wk", LeftPercent: 0, ResetsAt: reset},
	}}
	if left, known := resetGroup.UsedLeft("", now); !known || left != 100 || resetGroup.OutOfLimit("", now) {
		t.Fatalf("a reset group read as left = %d, known = %v, want 100 and available", left, known)
	}

	// A provider with one limit for every model keeps its tightest window.
	codex := Quota{Provider: "codex", Known: true, AsOf: now, Windows: []Window{
		{Label: "5h", LeftPercent: 80, ResetsAt: reset},
		{Label: "wk", LeftPercent: 0, ResetsAt: reset},
	}}
	if left, known := codex.UsedLeft("", now); !known || left != 0 || !codex.OutOfLimit("gpt-5.3-codex", now) {
		t.Fatalf("codex with its weekly window spent: left = %d, %v; want out of limit", left, known)
	}
	codex.Windows[1].LeftPercent = 55
	if left, known := codex.UsedLeft("", now); !known || left != 55 || codex.OutOfLimit("", now) {
		t.Fatalf("codex left = %d, %v; want its tightest window, 55", left, known)
	}

	// No reading: nothing is known, so nothing is out of limit.
	if left, known := (Quota{Provider: "agy"}).UsedLeft("", now); known || left != 0 {
		t.Fatalf("an unknown quota read as %d, %v", left, known)
	}
}

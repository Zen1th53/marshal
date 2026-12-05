package startup

import (
	"testing"
	"time"

	"github.com/Zen1th53/marshal/internal/usage"
)

// Startup readiness (doctor, the launch check) applies the picker's rule: an
// agy Gemini reading with room, taken after agy's provider-wide limit, keeps
// agy runnable as the Marshal. It reads the last saved figures only and
// never starts agy; a reading older than the limit, or none, keeps the
// cooldown.
func TestStartupReadinessUsesTheMarshalFamilyRule(t *testing.T) {
	now := time.Now()
	limitAt := now.Add(-time.Hour)
	reading := usage.Quota{Provider: "agy", Known: true, AsOf: now.Add(-time.Minute), Windows: []usage.Window{
		{Label: "Claude and GPT wk", LeftPercent: 0, ResetsAt: now.Add(48 * time.Hour)},
		{Label: "Gemini wk", LeftPercent: 60, ResetsAt: now.Add(48 * time.Hour)},
	}}
	saved := cachedFamilyReading
	t.Cleanup(func() { cachedFamilyReading = saved })
	asked := ""
	cachedFamilyReading = func(provider string, _ time.Time) (usage.Quota, bool) {
		asked = provider
		return reading, true
	}
	if !marshalFamilyRoom("agy", limitAt, now) || asked != "agy" {
		t.Fatal("a Gemini reading after the limit did not keep agy runnable")
	}
	if marshalFamilyRoom("agy", now.Add(-time.Second), now) {
		t.Fatal("a reading older than the limit overrode it")
	}
	asked = ""
	if marshalFamilyRoom("codex", limitAt, now) || asked != "" {
		t.Fatal("a provider without per-family limits was judged on a family")
	}
	cachedFamilyReading = func(string, time.Time) (usage.Quota, bool) { return usage.Quota{}, false }
	if marshalFamilyRoom("agy", limitAt, now) {
		t.Fatal("no reading overrode the cooldown")
	}
}

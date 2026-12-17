package tui

import (
	"strings"
	"testing"
	"time"

	"github.com/Zen1th53/marshal/internal/store"
	"github.com/Zen1th53/marshal/internal/usage"
)

// demoProviders is the overview the Providers view goldens paint: the
// prototype's four providers, one ready, one in a limit, one expired and
// one whose cooldown has ended.
func demoProviders(now time.Time) []store.ProviderStatus {
	return []store.ProviderStatus{
		{Provider: "agy", Model: "gemini-3.8-flash-low", VerifiedAt: now.Add(-26 * time.Hour), ExpiresAt: now.Add(-2 * time.Hour), Expired: true, ActiveLanes: 2},
		{Provider: "claude", Model: "claude-opus-5-5", VerifiedAt: now.Add(-4 * time.Hour), ExpiresAt: now.Add(20 * time.Hour), ActiveLanes: 2},
		{Provider: "codex", Model: "gpt-5.5-codex", VerifiedAt: now.Add(-6 * time.Hour), ExpiresAt: now.Add(18 * time.Hour), ActiveLanes: 3, LastLimitAt: now.Add(-40 * time.Minute), LastLimitReason: "usage limit reached", LimitUntil: now.Add(5 * time.Hour)},
		{Provider: "opencode", Model: "deepseek", VerifiedAt: now.Add(-2 * time.Hour), ExpiresAt: now.Add(22 * time.Hour), ActiveLanes: 1},
	}
}

func demoProviderPaint(now time.Time) providerPaint {
	return providerPaint{
		Snap:     providerSnapshot{Providers: demoProviders(now), Loaded: true, At: now.Add(-3 * time.Second)},
		Selected: "codex",
		Quotas: map[string]usage.Quota{
			"claude": {Provider: "claude", Known: true, AsOf: now.Add(-5 * time.Minute), Windows: []usage.Window{
				{Label: "5h", LeftPercent: 88, ResetsAt: now.Add(3 * time.Hour)},
				{Label: "wk", LeftPercent: 58, ResetsAt: now.Add(4*24*time.Hour + 2*time.Hour)},
			}},
			"codex":    {Provider: "codex", Known: true, AsOf: now.Add(-5 * time.Minute), Windows: []usage.Window{{Label: "wk", LeftPercent: 42, ResetsAt: now.Add(4 * 24 * time.Hour)}}},
			"agy":      {Provider: "agy", Reason: usage.NotExposed},
			"opencode": {Provider: "opencode", Reason: usage.NotExposed},
		},
	}
}

func TestProvidersViewLimitColumn(t *testing.T) {
	now := time.Date(2026, time.November, 2, 14, 2, 0, 0, time.Local)
	v := boardVisual{theme: NewTheme(ThemeNoColor, true, true), now: now}
	m := demoProviderPaint(now)
	m.Selected = "agy"
	m.Quotas["opencode"] = usage.Quota{Provider: "opencode", Known: true, AsOf: now.Add(-3 * time.Hour), Stale: true, Windows: []usage.Window{{Label: "wk", LeftPercent: 35, ResetsAt: now.Add(2 * 24 * time.Hour)}}}
	lines, _ := v.providerLines(m, 120)
	for _, row := range []struct{ provider, limit, reset string }{
		{"codex", "weekly 42% left", providerUntil(now.Add(4*24*time.Hour), now)},
		{"claude", "weekly 58% left", providerUntil(now.Add(4*24*time.Hour+2*time.Hour), now)},
		{"opencode", "weekly 35% left · Stale", providerUntil(now.Add(2*24*time.Hour), now)},
		{"agy", "no limits exposed", ""},
	} {
		var line string
		for _, candidate := range lines {
			fields := strings.Fields(StripANSI(candidate))
			if len(fields) >= 2 && fields[1] == row.provider {
				line = strings.Join(fields, " ")
				break
			}
		}
		want := strings.TrimSpace(row.limit + " " + row.reset)
		if !strings.Contains(line, want) {
			t.Errorf("%s limit column = %q, want %q", row.provider, line, want)
		}
	}
}

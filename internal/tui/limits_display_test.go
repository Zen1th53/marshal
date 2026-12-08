package tui

import (
	"strings"
	"testing"
	"time"

	"github.com/Zen1th53/marshal/internal/board/vm"
	"github.com/Zen1th53/marshal/internal/usage"
	"github.com/Zen1th53/marshal/internal/viewdata"
)

func readinessLimitsText(now time.Time, limits ...vm.ProviderLimits) string {
	v := boardVisual{theme: NewTheme(ThemeNoColor, true, false), now: now}
	var lines []string
	for _, line := range readyPageLines(v, vm.Board{Limits: limits}, now) {
		lines = append(lines, StripANSI(line.text))
	}
	return strings.Join(lines, "\n")
}

func TestReadinessLimitsUseLocalResetTime(t *testing.T) {
	now := time.Date(2026, 12, 7, 8, 0, 0, 0, time.FixedZone("fixture", 5*3600))
	reset := time.Date(2026, 12, 7, 8, 8, 0, 0, time.UTC)
	got := readinessLimitsText(now, vm.ProviderLimits{Provider: "agy",
		Rows: []vm.LimitRow{{Family: "Gemini", Window: "weekly", PercentLeft: 74, ResetsAt: reset}}})
	if !strings.Contains(got, "resets 13:08") {
		t.Fatalf("Readiness shows %q, want local reset at 13:08", got)
	}
}

func TestReadinessLimitsDateForNextWeek(t *testing.T) {
	now := time.Date(2026, 12, 7, 8, 0, 0, 0, time.UTC)
	got := readinessLimitsText(now, vm.ProviderLimits{Provider: "agy",
		Rows: []vm.LimitRow{{Window: "weekly", PercentLeft: 74, ResetsAt: now.Add(7*24*time.Hour + 5*time.Hour + 8*time.Minute)}}})
	if !strings.Contains(got, "resets Dec 14 13:08") {
		t.Fatalf("Readiness shows %q, want the reset date", got)
	}
}

func TestReadinessLimitsIncludeFamilyAndDisabled(t *testing.T) {
	now := time.Date(2026, 12, 7, 8, 0, 0, 0, time.UTC)
	q := usage.Quota{Provider: "agy", Known: true, Windows: []usage.Window{
		{Label: "Gemini wk", LeftPercent: 74, ResetsAt: now.Add(7 * 24 * time.Hour)},
		{Label: "Claude and GPT wk", Disabled: true},
	}}
	b := vm.Board{Now: now, Limits: []vm.ProviderLimits{providerLimits("agy", q, true, now)}}
	v := boardVisual{theme: NewTheme(ThemeNoColor, true, false), now: now}
	got := StripANSI(strings.Join(renderHomePage(v, b, homePageReady, &pageState{}, 80, 24), "\n"))
	for _, want := range []string{"Gemini weekly 74% left", "Claude and GPT weekly disabled"} {
		if !strings.Contains(got, want) {
			t.Errorf("Readiness shows %q, want %q", got, want)
		}
	}
}

func TestHomeMarshalMarksStaleLimits(t *testing.T) {
	now := time.Date(2026, 12, 7, 8, 0, 0, 0, time.UTC)
	q := usage.Quota{Provider: "codex", Known: true, AsOf: now.Add(-usage.FreshFor),
		Windows: []usage.Window{{Label: "5h", LeftPercent: 80, ResetsAt: now.Add(time.Hour)}}}
	in := v2MarshalIn{Now: now, Quotas: map[string]usage.Quota{"codex": q}}
	in.Probe.Lead = "codex"
	if got := (boardVisual{}).homeMarshal(buildV2Marshal(in)); !strings.Contains(got, "5h ~80%") {
		t.Fatalf("home Marshal line = %q, want a stale marker", got)
	}
	in.Now = now.Add(-time.Second)
	if got := (boardVisual{}).homeMarshal(buildV2Marshal(in)); !strings.Contains(got, "5h 80%") || strings.Contains(got, "~") {
		t.Fatalf("fresh home Marshal line = %q", got)
	}
}

func TestUnexposedOpencodeWording(t *testing.T) {
	now := time.Now()
	q := usage.Unexposed("opencode")
	want := "no OpenCode Go limits"
	got := readinessLimitsText(now, providerLimits("opencode", q, true, now))
	if !strings.Contains(got, want) || strings.Contains(got, "window unknown") {
		t.Errorf("Readiness shows %q, want %q", got, want)
	}
	v := boardVisual{theme: NewTheme(ThemeNoColor, true, false), now: now}
	for _, width := range []int{80, 140} {
		m := providerPaint{Snap: providerSnapshot{Loaded: true, At: now,
			Providers: []viewdata.ProviderStatus{{Provider: "opencode"}}}, Quotas: map[string]usage.Quota{"opencode": q}}
		lines, _ := v.providerLines(m, width)
		line := StripANSI(lines[4])
		if !strings.Contains(line, want) {
			t.Errorf("Providers at %d columns shows %q, want %q", width, line, want)
		}
	}
}

package tui

import (
	"fmt"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/Zen1th53/marshal/internal/board/vm"
	"github.com/Zen1th53/marshal/internal/usage"
)

func consoleLimitsFixture() vm.Board {
	now := time.Date(2026, time.March, 2, 13, 0, 0, 0, time.FixedZone("local", 5*3600))
	credits := 2
	l := vm.ProviderLimits{Provider: "codex", Account: "/private/home", Label: "~/.codex",
		Email: "dev…@example.com", Plan: "Team", Model: "example-model", Dispatch: true,
		State: vm.LimitUsable, ReadAt: now.Add(-2 * time.Minute), ResetCredits: &credits,
		Rows: []vm.LimitRow{
			{Window: "5h", PercentLeft: 58, ResetsAt: now.Add(65 * time.Minute).UTC()},
			{Window: "weekly", PercentLeft: 20, Drives: true, ResetsAt: now.Add(51 * time.Hour).UTC()},
		}}
	other := vm.ProviderLimits{Provider: "claude", Plan: "Max", Model: "example-long-model-name", Dispatch: true,
		State: vm.LimitOut, ReadAt: now.Add(-3 * time.Minute),
		Rows: []vm.LimitRow{{Window: "5h", PercentLeft: 0, ResetsAt: now.Add(27 * time.Hour)}}}
	return vm.Board{Now: now, Limits: []vm.ProviderLimits{l, other}}
}

// Snapshot only the Limits section of the real page, leaving the shared
// header, checklist, host figures and footer to their own goldens.
func TestConsoleLimitsGolden(t *testing.T) {
	b := consoleLimitsFixture()
	b.Accounts = vm.Accounts(b.Limits, b.Now)
	for _, size := range [][2]int{{80, 24}, {120, 40}} {
		w, h := size[0], size[1]
		path := fmt.Sprintf("testdata/board/console/limits-%dx%d.golden", w, h)
		want, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		page := renderHomePage(boardVisual{}, b, homePageReady, &pageState{consoleLimits: true}, w, h)
		var lines []string
		for _, line := range page[3:] {
			line = strings.TrimRight(StripANSI(line), " ")
			if line == "" {
				break
			}
			lines = append(lines, line)
		}
		if got := strings.Join(lines, "\n") + "\n"; got != string(want) {
			t.Errorf("%s: got\n%s\nwant\n%s", path, got, want)
		}
	}
	classic := strings.Join(renderHomePage(boardVisual{}, b, homePageReady, &pageState{}, 120, 40), "\n")
	if strings.Contains(classic, "Has room now") || !strings.Contains(classic, "58% left") {
		t.Errorf("classic limits changed: %s", classic)
	}
}

func TestConsoleLimitsAccounts(t *testing.T) {
	b := consoleLimitsFixture()
	l := &b.Limits[0]
	l.ResetCredits = nil
	l.Rows = l.Rows[:1]
	l.Rows[0].Drives = true
	render := func() string {
		b.Accounts = vm.Accounts(b.Limits, b.Now)
		return strings.Join(renderHomePage(boardVisual{}, b, homePageReady, &pageState{consoleLimits: true}, 120, 40), "\n")
	}
	check := func(want, absent []string) {
		t.Helper()
		got := render()
		for _, s := range want {
			if !strings.Contains(got, s) {
				t.Errorf("missing %q in %s", s, got)
			}
		}
		for _, s := range append(absent, "/private/", "~/.codex", "developer@example.com") {
			if strings.Contains(got, s) {
				t.Errorf("unexpected %q in %s", s, got)
			}
		}
	}
	check([]string{"Has room now"}, []string{"limit reset", "Runs out first", "Resets next", "dev…@"})
	zero := 0
	l.ResetCredits = &zero
	l.Rows[0].ResetsAt = b.Now
	check([]string{"Unknown: awaiting new reading", "Reset passed"}, []string{"42% used", "limit reset"})
	l.Rows[0].ResetsAt = b.Now.Add(time.Hour)
	l.Stale = true
	check([]string{"Unknown: stale, read 2m ago"}, []string{"Has room now"})
	l.Stale = false
	l.Rows[0].PercentLeft = 0
	l.State = vm.LimitOut
	l.Email = "developer@example.com"
	second := vm.ProviderLimits{Provider: "codex", Account: "/private/other", Label: "~/.codex-2", Email: "ops…@example.org",
		ReadAt: b.Now.Add(-time.Minute), Rows: []vm.LimitRow{{Window: "5h", PercentLeft: 40}}}
	b.Limits = append(b.Limits, second)
	check([]string{"Updated 1m ago", "Codex 1", "Dispatch", "Limit reached · back 14:00 (in 1h)", "Resets next", "ops…@example.org"}, []string{"Runs out first"})
}

func TestUsageKeyOptionalLimits(t *testing.T) {
	key := func(credits *int, allowed *bool) string {
		return usageKey([]usage.Quota{{Provider: "codex", ResetCredits: credits, UsageAllowed: allowed}}, time.Time{})
	}
	zero, otherZero, one := 0, 0, 1
	no, otherNo, yes := false, false, true
	if key(&zero, &no) != key(&otherZero, &otherNo) {
		t.Fatal("key includes pointer identity")
	}
	seen := map[string]bool{}
	for _, c := range []*int{nil, &zero, &one} {
		for _, a := range []*bool{nil, &no, &yes} {
			k := key(c, a)
			if seen[k] {
				t.Fatal("optional quota change did not invalidate key")
			}
			seen[k] = true
		}
	}
}

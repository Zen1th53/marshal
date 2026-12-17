package tui

import (
	"math"
	"strings"
	"testing"
	"time"

	"github.com/Zen1th53/marshal/internal/app"
	"github.com/Zen1th53/marshal/internal/store"
	"github.com/Zen1th53/marshal/internal/usage"
	"github.com/Zen1th53/marshal/internal/viewdata"
)

func TestLiveProviderLimitPresentation(t *testing.T) {
	used := 99.7
	if got := limitPercent(100 - used); got != "0.3%" {
		t.Fatalf("provider percent arithmetic rendered %q", got)
	}
	now := time.Date(2026, 12, 1, 12, 0, 0, 0, time.UTC)
	work := usage.Quota{Provider: "codex", Label: "work", Known: true, From: "codex app-server",
		AsOf: now.Add(-20 * time.Second), ReadAt: now, Err: "Codex did not respond",
		Windows: []usage.Window{
			{Label: "Invalid", LeftPercent: math.NaN(), ResetsAt: now.Add(time.Minute)},
			{Label: "Daily", LeftPercent: 0.9, ResetsAt: now.Add(time.Minute), Duration: 24 * time.Hour},
			{Label: "Weekly", LeftPercent: 0.2, ResetsAt: now.Add(time.Hour), Duration: 7 * 24 * time.Hour},
		},
	}
	personal := usage.Quota{Provider: "codex", Account: "personal", Label: "personal", Known: true, From: "codex app-server",
		AsOf: now, Windows: []usage.Window{{Label: "Monthly", LeftPercent: 5.3, ResetsAt: now.Add(2 * time.Hour)}},
	}
	in := v2MarshalIn{Now: now, Quotas: map[string]usage.Quota{"codex": work}, QuotaAccounts: []usage.Quota{work, personal}}
	var workSeen, personalSeen bool
	for _, card := range buildV2Limits(in) {
		switch card.Label {
		case "work":
			workSeen = card.Stale && card.Err == work.Err && card.From == work.From && card.ReadAt.Equal(now) &&
				len(card.Rows) == 3 && card.Rows[0].PercentLeft == -1 && card.Rows[0].ExactLeft == nil &&
				card.Rows[1].Label == "Daily" && card.Rows[1].Duration == 24*time.Hour &&
				card.Rows[1].PercentLeft == usageLeft(work.Windows[1]) && card.Rows[1].ExactLeft != nil && *card.Rows[1].ExactLeft == 0.9
		case "personal":
			personalSeen = len(card.Rows) == 1 && card.Rows[0].Label == "Monthly"
		}
	}
	if !workSeen || !personalSeen {
		t.Fatal("the frame lost account information, source, the last error, or exact windows")
	}
	visual := boardVisual{now: now, theme: NewTheme(ThemeNoColor, true, true), vitals: vitalsData{
		read: true, quotas: []usage.Quota{work, personal}, installed: map[string]bool{"codex": true},
	}}
	line, _ := visual.vitalsLine(175)
	for _, phrase := range []string{"Weekly", "0.2% left", "updated 20s ago", "Stale", work.Err} {
		if !strings.Contains(StripANSI(line), phrase) {
			t.Errorf("vitals missing %q: %s", phrase, StripANSI(line))
		}
	}
	rows, _ := visual.providerLines(providerPaint{
		Snap:     providerSnapshot{Loaded: true, Providers: []viewdata.ProviderStatus{{Provider: "codex"}}},
		Quotas:   in.Quotas,
		Selected: "codex",
	}, 120)
	text := StripANSI(strings.Join(rows, "\n"))
	for _, phrase := range []string{"0.2% left", "Stale", "updated 20s ago", "codex app-server", work.Err} {
		if !strings.Contains(text, phrase) {
			t.Errorf("Providers view missing %q: %s", phrase, text)
		}
	}
	// The vitals show the account workers run with (the "" account): its
	// windows passing never moves the figure to another account's.
	visual.now = now.Add(time.Hour + time.Second)
	line, _ = visual.vitalsLine(175)
	if strings.Contains(StripANSI(line), "Monthly") || strings.Contains(StripANSI(line), "5.3% left") {
		t.Errorf("vitals moved to another account's window: %s", StripANSI(line))
	}
}

func TestProviderFactsKeepEvidenceSeparate(t *testing.T) {
	now := time.Date(2026, 12, 1, 12, 0, 0, 0, time.UTC)
	in := v2MarshalIn{Now: now,
		Checks: map[string]app.ProviderCheck{"codex": {CheckedAt: now, Installed: true, Version: "0.171.0",
			Auth: app.ProviderAuthObservation{Status: app.AuthStatusNotSignedIn, Source: "codex login status", ObservedAt: now}}},
		Providers: map[string]store.ProviderStatus{"codex": {VerifiedAt: now.Add(-time.Hour), ExpiresAt: now.Add(23 * time.Hour)}},
		Quotas: map[string]usage.Quota{
			"codex":    {Known: true, AsOf: now, Provider: "codex"},
			"agy":      {Known: true, AsOf: now, Provider: "agy", From: "agy /usage"},
			"opencode": {Provider: "opencode", Reason: usage.NotExposed},
		},
	}
	codex := in.providerFacts("codex")
	if codex.Installation != "Yes" || codex.SignIn != "No" || codex.Version != "0.171.0" || codex.VerifiedTill.IsZero() {
		t.Fatalf("Codex facts were conflated: %+v", codex)
	}
	if agy := in.providerFacts("agy"); agy.SignIn != "Yes" || agy.AuthSource != "agy /usage" || !agy.VerifiedAt.IsZero() {
		t.Fatalf("agy evidence did not stay separate from its harness: %+v", agy)
	}
	in.Now = now.Add(usage.FreshFor)
	if agy := in.providerFacts("agy"); agy.SignIn != "Unknown" {
		t.Fatalf("an old quota still says signed in: %+v", agy)
	}
	if opencode := in.providerFacts("opencode"); opencode.SignIn != "Unknown" {
		t.Fatalf("unexposed quota was treated as auth evidence: %+v", opencode)
	}
}

func TestProviderLoginCompletionRecognizesOnlySignInCommands(t *testing.T) {
	for _, tc := range []struct {
		args []string
		want bool
	}{
		{[]string{"login"}, true},
		{[]string{"login", "--device-auth"}, true},
		{[]string{"auth", "login"}, true},
		{[]string{"login", "status"}, false},
		{[]string{"auth", "login", "--help"}, false},
		{[]string{"auth", "logout"}, false},
		{[]string{"run", "login"}, false},
		{[]string{"--", "login"}, false},
		{[]string{"--prompt", "login"}, false},
	} {
		if got := isAuthLoginSubcommand(tc.args); got != tc.want {
			t.Errorf("%v: got sign-in command %v, want %v", tc.args, got, tc.want)
		}
	}
}

func TestUnknownProviderLimitsExplainWhy(t *testing.T) {
	now := time.Now()
	claude := usage.Quota{Provider: "claude", Reason: usage.ReasonNotSignedIn}
	opencode := usage.Quota{Provider: "opencode", Reason: usage.NotExposed}
	visual := boardVisual{now: now, theme: NewTheme(ThemeNoColor, true, true), vitals: vitalsData{
		read: true, quotas: []usage.Quota{claude, opencode}, installed: map[string]bool{"claude": true, "opencode": true},
	}}
	line, _ := visual.vitalsLine(100)
	for _, want := range []string{"sign in to Claude", "limits not reported"} {
		if !strings.Contains(StripANSI(line), want) {
			t.Errorf("vitals missing %q: %s", want, line)
		}
	}
	rows, _ := visual.providerLines(providerPaint{
		Snap:     providerSnapshot{Loaded: true, Providers: []viewdata.ProviderStatus{{Provider: "claude"}, {Provider: "opencode"}}},
		Quotas:   map[string]usage.Quota{"claude": claude, "opencode": opencode},
		Selected: "claude",
	}, 100)
	text := StripANSI(strings.Join(rows, "\n"))
	for _, want := range []string{"sign in to Claude", "claude auth login", "limits not reported"} {
		if !strings.Contains(text, want) {
			t.Errorf("Providers view missing %q:\n%s", want, text)
		}
	}
	// A provider whose first limit read is still pending says so. OpenCode
	// reports no limits Marshal can read, so since v0.9.0 ("OpenCode shows
	// one consistent statement") it says the same before and after a read.
	visual.vitals.quotas = []usage.Quota{claude}
	visual.vitals.installed["codex"] = true
	line, _ = visual.vitalsLine(160)
	if s := StripANSI(line); !strings.Contains(s, "codex checking…") || !strings.Contains(s, "limits not reported") {
		t.Errorf("pending initial read: %s", line)
	}
}

package vm

import (
	"math"
	"testing"
	"time"
)

var statusNow = time.Date(2026, 3, 2, 13, 0, 0, 400e6, time.UTC)

func statusRows(five, week int, reset5h, resetWk time.Duration) []LimitRow {
	return []LimitRow{
		{Window: "5h", PercentLeft: five, ResetsAt: statusNow.Add(reset5h)},
		{Window: "weekly", PercentLeft: week, ResetsAt: statusNow.Add(resetWk)},
	}
}

// oneAccount is the normal user: one Codex, one Claude and one agy account.
func oneAccount() Board {
	return Board{
		Now:     statusNow,
		Marshal: Marshal{Provider: "codex", Limit5hPct: 58, WeeklyPct: 20},
		Limits: []ProviderLimits{
			{Provider: "codex", State: LimitUsable, Dispatch: true, Label: "~/.codex", Rows: statusRows(58, 20, 65*time.Minute, 51*time.Hour)},
			{Provider: "claude", State: LimitUsable, Dispatch: true, Rows: statusRows(90, 90, time.Hour, 72*time.Hour)},
			{Provider: "agy", State: LimitUsable, Dispatch: true, Rows: statusRows(90, 90, time.Hour, 72*time.Hour)},
		},
	}
}

func severalAccounts() Board {
	b := oneAccount()
	b.Limits = append(b.Limits,
		ProviderLimits{Provider: "codex", Account: "/home/user/.codex-2", Label: "~/.codex-2", Email: "dev…@example.com", Rows: statusRows(0, 60, 65*time.Minute, 51*time.Hour)},
		ProviderLimits{Provider: "codex", Account: "/home/user/.codex-3", Label: "~/.codex-3", ResetCredits: new(2), Rows: statusRows(40, 60, time.Hour, 51*time.Hour)})
	return b
}

func TestConsoleLimitsAndResets(t *testing.T) {
	five, week := statusNow.Add(65*time.Minute), statusNow.Add(51*time.Hour)
	for _, tc := range []struct {
		name   string
		b      Board
		edit   func(*Board)
		limits *LimitsStatus
		resets *ResetsStatus
	}{
		{"one account", oneAccount(), nil,
			&LimitsStatus{Full: "5h 42% used (1h05m) · wk 80% used (2d3h)", Medium: "5h 42% used · wk 80% used", Short: "wk 80% used", Timed: true, Reset5h: five, ResetWk: week},
			&ResetsStatus{Full: "resets 2d3h (Mar 4 16:00)", Medium: "resets 2d3h", Short: "resets 2d3h", At: week}},
		{"several accounts", severalAccounts(), nil,
			&LimitsStatus{Full: "5h 42% used (1h05m) · wk 80% used (2d3h)", Medium: "5h 42% used · wk 80% used", Short: "wk 80% used", Timed: true, Reset5h: five, ResetWk: week},
			&ResetsStatus{Full: "room 2/3 · next dev…@example.com 1h05m (14:05) · 2 resets Codex 3", Medium: "room 2/3 · next dev…@example.com 1h05m · 2 resets", Short: "next 1h05m·2r", At: five,
				BesideLimits: &ResetsBeside{Full: "room 2/3 · next dev…@example.com 1h05m (14:05) · 2 resets Codex 3", Medium: "room 2/3 · next dev…@example.com 1h05m · 2 resets", Short: "next 1h05m·2r"}}},
		{"the account in use is limited, of several", severalAccounts(), func(b *Board) {
			b.Marshal.WeeklyPct = 0
			b.Limits[0].State, b.Limits[0].Rows = LimitOut, statusRows(58, 0, 65*time.Minute, 30*time.Minute)
			b.Limits[3].Rows = statusRows(50, 60, time.Hour, 51*time.Hour)
			b.Limits[4].ResetCredits = nil
		},
			&LimitsStatus{Full: "5h 42% used (1h05m) · wk 100% used (30m)", Medium: "5h 42% used · wk 100% used", Short: "wk 100% used", Timed: true, Reset5h: five, ResetWk: statusNow.Add(30 * time.Minute)},
			&ResetsStatus{Full: "room 2/3 · next Codex 1 30m (13:30)", Medium: "room 2/3 · next Codex 1 30m", Short: "next 30m", At: statusNow.Add(30 * time.Minute),
				BesideLimits: &ResetsBeside{Full: "room 2/3 · next Codex 1", Medium: "room 2/3 · next Codex 1", Short: "room 2/3"}}},
		{"limited", oneAccount(), func(b *Board) {
			b.Marshal.Limit5hPct = 0
			b.Limits[0].State, b.Limits[0].Rows = LimitOut, statusRows(0, 20, 65*time.Minute, 51*time.Hour)
		},
			&LimitsStatus{Full: "5h 100% used (1h05m) · wk 80% used (2d3h)", Medium: "5h 100% used · wk 80% used", Short: "5h 100% used", Timed: true, Reset5h: five, ResetWk: week},
			&ResetsStatus{Full: "resets 1h05m (14:05)", Medium: "resets 1h05m", Short: "resets 1h05m", Tone: ToneBad, At: five}},
		{"a reset has passed", oneAccount(), func(b *Board) {
			b.Marshal.WeeklyPct = -1
			b.Limits[0].Rows = statusRows(58, -1, -time.Minute, time.Hour)
		},
			&LimitsStatus{Full: "5h reset · awaiting reading", Medium: "5h reset · awaiting reading", Short: "5h reset · awaiting reading"}, nil},
		{"an old reading", oneAccount(), func(b *Board) { b.Limits[0].AsOf = statusNow.Add(-31 * time.Minute) },
			&LimitsStatus{Full: "5h 42% used (1h05m) · wk 80% used (2d3h) stale", Medium: "5h 42% used · wk 80% used stale", Short: "wk 80% used stale", Stale: true, Timed: true, Reset5h: five, ResetWk: week}, nil},
		{"signed out", oneAccount(), func(b *Board) { b.Limits[0].State = LimitNotSignedIn }, nil, nil},
		{"no limits known", oneAccount(), func(b *Board) {
			b.Marshal.Limit5hPct, b.Marshal.WeeklyPct, b.Limits[0].Rows = -1, -1, nil
		}, nil, nil},
		{"no provider", oneAccount(), func(b *Board) { b.Marshal = Marshal{} }, nil, nil},
		{"no clock", oneAccount(), func(b *Board) { b.Now = time.Time{} }, nil, nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if tc.edit != nil {
				tc.edit(&tc.b)
			}
			got := ProjectConsole(tc.b).Status
			if (got.Limits == nil) != (tc.limits == nil) || got.Limits != nil && *got.Limits != *tc.limits {
				t.Errorf("limits:\n got %+v\nwant %+v", got.Limits, tc.limits)
			}
			if (got.Resets == nil) != (tc.resets == nil) {
				t.Fatalf("resets:\n got %+v\nwant %+v", got.Resets, tc.resets)
			}
			if got.Resets == nil {
				return
			}
			gotBeside, wantBeside := got.Resets.BesideLimits, tc.resets.BesideLimits
			if (gotBeside == nil) != (wantBeside == nil) || gotBeside != nil && *gotBeside != *wantBeside {
				t.Errorf("beside limits:\n got %+v\nwant %+v", gotBeside, wantBeside)
			}
			g, w := *got.Resets, *tc.resets
			g.BesideLimits, w.BesideLimits = nil, nil
			if g != w {
				t.Errorf("resets:\n got %+v\nwant %+v", g, w)
			}
		})
	}
}

// Tokens is the chat's context. The run total is never measured, so it is
// not shown in its place.
func TestConsoleTokens(t *testing.T) {
	b := Board{Plan: Plan{TokensKnown: true, Tokens: 450}}
	if got := ProjectConsole(b).Status.Tokens; got != nil {
		t.Fatalf("the run total is shown as context: %d", *got)
	}
	b.Marshal.ContextUsed = 12300
	if got := ProjectConsole(b).Status.Tokens; got == nil || *got != 12300 {
		t.Fatalf("context tokens: %v", got)
	}
}

func TestRateFigure(t *testing.T) {
	if RateFigure(nil) != nil || ProjectConsole(Board{}).Status.Rate != nil {
		t.Fatal("an unmeasured speed has a figure")
	}
	for _, bad := range []float64{0, -1, 1e6, math.NaN(), math.Inf(1), math.Inf(-1)} {
		if got := RateFigure(&bad); got != nil {
			t.Errorf("%v gives %d", bad, *got)
		}
	}
	for rate, want := range map[float64]int{0.2: 0, 0.99: 0, 1: 1, 2.29: 2, 41.5: 42} {
		b := Board{Marshal: Marshal{Rate: &rate}}
		if got := ProjectConsole(b).Status.Rate; got == nil || *got != want {
			t.Errorf("%v gives %v, want %d", rate, got, want)
		}
	}
}

package vm

import (
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/Zen1th53/marshal/internal/usage"
)

// accountsNow is 13:00 in a zone other than UTC, so clocks prove the zone.
var accountsNow = time.Date(2026, 12, 9, 13, 0, 0, 0, time.FixedZone("CET", 3600))

func limitRow(window string, left int, in time.Duration) LimitRow {
	return LimitRow{Window: window, PercentLeft: left, ResetsAt: accountsNow.Add(in)}
}

// readAccount is a reading of the Codex account in the folder label.
func readAccount(label string, state LimitState, rows ...LimitRow) ProviderLimits {
	return ProviderLimits{Provider: "codex", Account: label, Label: label, State: state, Rows: rows,
		AsOf: accountsNow.Add(-time.Minute), ReadAt: accountsNow.Add(-time.Minute)}
}

func TestAccountRoomState(t *testing.T) {
	const h = time.Hour
	yes, no := true, false
	with := func(l ProviderLimits, edit func(*ProviderLimits)) ProviderLimits { edit(&l); return l }
	usable := readAccount("a", LimitUsable, limitRow("5h", 58, h), limitRow("weekly", 20, 48*h))
	// The collector writes a window whose reset has passed like this.
	rolled := LimitRow{Window: "5h", PercentLeft: 100, NotStarted: true}
	fresh := limitRow("5h", 100, 5*h)
	fresh.NotStarted = true
	model := limitRow("weekly", 0, 48*h)
	model.Family, model.OtherModel = "GPT-5.3-Codex-Spark", true
	named := model
	named.OtherModel = false
	undated := LimitRow{Window: "weekly", PercentLeft: 0}
	for _, c := range []struct {
		name         string
		in           ProviderLimits
		state        RoomState
		used5h, used int
		back         time.Duration // from now; 0 unknown
	}{
		{"usable", usable, RoomAvailable, 42, 80, 0},
		{"usage allowed", with(usable, func(l *ProviderLimits) { l.UsageAllowed = &yes }), RoomAvailable, 42, 80, 0},
		{"usage refused though usable", with(usable, func(l *ProviderLimits) { l.UsageAllowed = &no }), RoomUnknown, 42, 80, 0},
		{"another model's window is spent", readAccount("a", LimitUsable, limitRow("5h", 58, h), model), RoomAvailable, 42, -1, 0},
		{"5h spent", readAccount("a", LimitOut, limitRow("5h", 0, h), limitRow("weekly", 20, 48*h)), RoomLimited, 100, 80, h},
		{"both spent: the latest reset", readAccount("a", LimitOut, limitRow("weekly", 0, 48*h), limitRow("5h", 0, h)), RoomLimited, 100, 100, 48 * h},
		{"a spent window without a reset time", readAccount("a", LimitOut, limitRow("5h", 0, h), undated), RoomLimited, 100, 100, 0},
		{"a reset that is no real date", readAccount("a", LimitOut, LimitRow{Window: "5h", ResetsAt: time.Unix(accountsNow.UnixMilli(), 0)}), RoomLimited, 100, -1, 0},
		{"a reported limit without a spent window", readAccount("a", LimitOut, limitRow("5h", 40, h)), RoomLimited, 60, -1, 0},
		{"reset passed", readAccount("a", LimitUsable, limitRow("5h", 40, -time.Minute), limitRow("weekly", 20, 48*h)), RoomUnknown, -1, 80, 0},
		{"reset passed while out", readAccount("a", LimitOut, limitRow("5h", 0, 0)), RoomUnknown, -1, -1, 0},
		{"reset passed as the collector writes it", readAccount("a", LimitUsable, rolled, limitRow("weekly", 20, 48*h)), RoomUnknown, -1, 80, 0},
		{"5h passed, weekly still spent", readAccount("a", LimitOut, rolled, limitRow("weekly", 0, 48*h)), RoomLimited, -1, 100, 48 * h},
		{"a new window that has not started", readAccount("a", LimitUsable, fresh), RoomAvailable, 0, -1, 0},
		{"marked stale", with(usable, func(l *ProviderLimits) { l.Stale = true }), RoomUnknown, 42, 80, 0},
		{"read failed", with(usable, func(l *ProviderLimits) { l.Err = "timed out" }), RoomUnknown, 42, 80, 0},
		{"old reading", with(usable, func(l *ProviderLimits) { l.AsOf = accountsNow.Add(-usage.FreshFor) }), RoomUnknown, 42, 80, 0},
		{"not checked", readAccount("a", LimitNotChecked), RoomUnknown, -1, -1, 0},
		{"not signed in", readAccount("a", LimitNotSignedIn), RoomUnknown, -1, -1, 0},
		{"no figure reported", readAccount("a", LimitUsable, LimitRow{PercentLeft: -1}), RoomUnknown, -1, -1, 0},
		{"another account with room", readAccount("a", "", limitRow("5h", 58, h), named), RoomAvailable, 42, -1, 0},
		{"another account, spent", readAccount("a", "", limitRow("5h", 0, h)), RoomLimited, 100, -1, h},
		{"another account, only a model's window", readAccount("a", "", named), RoomUnknown, -1, -1, 0},
	} {
		t.Run(c.name, func(t *testing.T) {
			got := Accounts([]ProviderLimits{c.in}, accountsNow)
			if len(got) != 1 {
				t.Fatalf("accounts: %+v", got)
			}
			a := got[0]
			var back time.Time
			if c.back != 0 {
				back = accountsNow.Add(c.back)
			}
			if a.State != c.state || a.Used5h != c.used5h || a.UsedWk != c.used || !a.ReturnsAt.Equal(back) {
				t.Errorf("got %s 5h %d wk %d back %v; want %s 5h %d wk %d back %v", a.State, a.Used5h, a.UsedWk, a.ReturnsAt, c.state, c.used5h, c.used, back)
			}
			if a.ResetsNext || a.Label != "" {
				t.Errorf("a provider's only account is compared or named: %+v", a)
			}
		})
	}
}

// Reading the accounts leaves the Board's own rows as they were.
func TestAccountsKeepsRows(t *testing.T) {
	in := []ProviderLimits{readAccount("a", "", LimitRow{Family: "Spark", Window: "5h", PercentLeft: 5})}
	Accounts(in, accountsNow)
	if in[0].Rows[0].OtherModel {
		t.Fatal("Accounts changed the limit rows")
	}
}

func TestAccountsOrder(t *testing.T) {
	const h = time.Hour
	dispatch := readAccount("dispatch", LimitOut, limitRow("weekly", 0, 72*h))
	dispatch.Dispatch = true
	in := []ProviderLimits{
		dispatch,
		{Provider: "opencode", State: LimitUsable, Dispatch: true},
		{Provider: "agy", State: LimitNotInstalled, Dispatch: true},
		readAccount("unread", LimitNotChecked),
		readAccount("later", "", limitRow("5h", 0, 3*h)),
		readAccount("undated", "", LimitRow{Window: "5h"}),
		readAccount("sooner", "", limitRow("5h", 0, h)),
		readAccount("no weekly", "", limitRow("5h", 90, h)),
		readAccount("little", "", limitRow("weekly", 10, h)),
		readAccount("most", "", limitRow("weekly", 90, h)),
	}
	var order []string
	for _, a := range Accounts(in, accountsNow) {
		order = append(order, a.Account)
		if a.ResetsNext != (a.Account == "sooner") {
			t.Errorf("%s resets next = %v", a.Account, a.ResetsNext)
		}
	}
	if got := strings.Join(order, ", "); got != "dispatch, most, little, no weekly, sooner, later, undated, unread" {
		t.Fatalf("order: %s", got)
	}
}

// One account per provider needs no name. Several are named by masked email
// or number, and keep the name whatever their limits or the one in use.
func TestAccountNames(t *testing.T) {
	account := func(folder, email string, left int) ProviderLimits {
		l := readAccount(folder, "", limitRow("5h", left, time.Hour))
		l.Email = email
		return l
	}
	claude := account("", "own…@example.com", 50)
	claude.Provider = "claude"
	for _, c := range []struct {
		name string
		in   []ProviderLimits
		want map[string]string // by folder
	}{
		{"one per provider", []ProviderLimits{account("~/.codex", "dev…@example.com", 50), claude}, map[string]string{"~/.codex": "", "": ""}},
		{"emails", []ProviderLimits{account("~/.codex", "dev…@example.com", 50), account("~/.codex-2", "ops…@example.com", 0), claude},
			map[string]string{"~/.codex": "dev…@example.com", "~/.codex-2": "ops…@example.com", "": ""}},
		{"no emails", []ProviderLimits{account("~/.codex", "", 0), account("~/.codex-3", "", 50)},
			map[string]string{"~/.codex": "Codex 1", "~/.codex-3": "Codex 3"}},
		{"emails that mask alike", []ProviderLimits{account("~/.codex", "dev…@example.com", 50), account("~/.codex-2", "dev…@example.com", 50), account("~/.codex-3", "ops…@example.com", 50)},
			map[string]string{"~/.codex": "Codex 1", "~/.codex-2": "Codex 2", "~/.codex-3": "ops…@example.com"}},
		{"an email that is not masked", []ProviderLimits{account("~/.codex", "developer@example.com", 50), account("~/.codex-2", "", 50)},
			map[string]string{"~/.codex": "Codex 1", "~/.codex-2": "Codex 2"}},
		{"folders without a number", []ProviderLimits{account("~/.codex-work", "", 50), account("~/.codex-2", "", 50), account("~/.codex", "", 50), account("~/.codex-home", "", 50), account("elsewhere", "", 50)},
			map[string]string{"~/.codex": "Codex 1", "~/.codex-2": "Codex 2", "elsewhere": "Codex 3", "~/.codex-home": "Codex 4", "~/.codex-work": "Codex 5"}},
	} {
		t.Run(c.name, func(t *testing.T) {
			reversed := slices.Clone(c.in)
			slices.Reverse(reversed)
			reversed[0].Dispatch = true
			for _, in := range [][]ProviderLimits{c.in, reversed} {
				got := Accounts(in, accountsNow)
				if len(got) != len(c.in) {
					t.Fatalf("accounts: %+v", got)
				}
				for _, a := range got {
					if a.Label != c.want[a.Account] || strings.Contains(a.Email, "developer") {
						t.Errorf("%q is named %q, want %q", a.Account, a.Label, c.want[a.Account])
					}
				}
			}
		})
	}
}

func TestResetsText(t *testing.T) {
	const h = time.Hour
	n := func(i int) *int { return &i }
	credit := func(l ProviderLimits, c int) ProviderLimits { l.ResetCredits = n(c); return l }
	mail := func(l ProviderLimits, m string) ProviderLimits { l.Email = m; return l }
	of := func(provider string, l ProviderLimits) ProviderLimits { l.Provider = provider; return l }
	first := func(l ProviderLimits) ProviderLimits { l.Dispatch = true; return l }
	room := func(folder string) ProviderLimits { return readAccount(folder, "", limitRow("5h", 50, 2*h)) }
	spent := func(folder string, in time.Duration) ProviderLimits {
		return readAccount(folder, "", limitRow("5h", 0, in))
	}
	// one is what a normal user has: one account of each provider.
	one := func(codex ProviderLimits) []ProviderLimits {
		return []ProviderLimits{of("claude", spent("", h)), first(codex), of("agy", room(""))}
	}
	stale := room("~/.codex")
	stale.Stale = true
	unread := readAccount("~/.codex-9", LimitNotChecked)
	five := []ProviderLimits{first(room("~/.codex")), mail(spent("~/.codex-2", 65*time.Minute), "dev…@example.com"),
		credit(room("~/.codex-3"), 2), room("~/.codex-4"), spent("~/.codex-5", 3*h)}
	type texts [3]string // full, medium, short
	for _, c := range []struct {
		name   string
		in     []ProviderLimits
		engine string
		alone  texts // no reset time in the limits element
		beside texts // the limits element has it
		tone   Tone
	}{
		{"one account", one(readAccount("~/.codex", LimitUsable, limitRow("5h", 58, 65*time.Minute), limitRow("weekly", 80, 48*h))), "codex",
			texts{"resets 1h05m (14:05)", "resets 1h05m", "resets 1h05m"}, texts{}, ToneNone},
		{"one account, the week is tighter", one(readAccount("~/.codex", LimitUsable, limitRow("5h", 58, h), limitRow("weekly", 20, 51*h))), "codex",
			texts{"resets 2d3h (Dec 11 16:00)", "resets 2d3h", "resets 2d3h"}, texts{}, ToneNone},
		{"one account, limited", one(readAccount("~/.codex", LimitOut, limitRow("5h", 0, h), limitRow("weekly", 0, 2*h))), "codex",
			texts{"resets 2h (15:00)", "resets 2h", "resets 2h"}, texts{}, ToneBad},
		{"one account with a reset to use", one(credit(room("~/.codex"), 2)), "codex",
			texts{"resets 2h (15:00)", "resets 2h", "resets 2h"}, texts{}, ToneNone},
		{"one account, reset passed", one(readAccount("~/.codex", LimitUsable, limitRow("5h", 0, -h))), "codex", texts{}, texts{}, ToneNone},
		{"one account, reset unknown", one(readAccount("~/.codex", LimitUsable, LimitRow{Window: "5h", PercentLeft: 50})), "codex", texts{}, texts{}, ToneNone},
		{"one account, limited, return unknown", one(readAccount("~/.codex", LimitOut)), "codex", texts{}, texts{}, ToneNone},
		{"one account, stale", one(stale), "codex", texts{}, texts{}, ToneNone},
		{"one account, unread", one(unread), "codex", texts{}, texts{}, ToneNone},
		{"another engine", one(room("~/.codex")), "claude", texts{"resets 1h (14:00)", "resets 1h", "resets 1h"}, texts{}, ToneBad},
		{"an engine without limits", one(room("~/.codex")), "opencode", texts{}, texts{}, ToneNone},
		{"no accounts", nil, "codex", texts{}, texts{}, ToneNone},

		{"five accounts", five, "codex",
			texts{"room 3/5 · next dev…@example.com 1h05m (14:05) · 2 resets Codex 3", "room 3/5 · next dev…@example.com 1h05m · 2 resets", "next 1h05m·2r"},
			texts{"room 3/5 · next dev…@example.com 1h05m (14:05) · 2 resets Codex 3", "room 3/5 · next dev…@example.com 1h05m · 2 resets", "next 1h05m·2r"}, ToneNone},
		{"the engine's account is next", []ProviderLimits{first(spent("~/.codex", h)), room("~/.codex-2")}, "codex",
			texts{"room 1/2 · next Codex 1 1h (14:00)", "room 1/2 · next Codex 1 1h", "next 1h"},
			texts{"room 1/2 · next Codex 1", "room 1/2 · next Codex 1", "room 1/2"}, ToneNone},
		{"several accounts of another provider", append(five[:2:2], of("claude", room(""))), "claude",
			texts{"codex room 1/2 · next dev…@example.com 1h05m (14:05)", "codex room 1/2 · next dev…@example.com 1h05m", "codex next 1h05m"},
			texts{"codex room 1/2 · next dev…@example.com 1h05m (14:05)", "codex room 1/2 · next dev…@example.com 1h05m", "codex next 1h05m"}, ToneNone},
		{"resets to use on two accounts", []ProviderLimits{credit(room("~/.codex"), 2), credit(room("~/.codex-2"), 1), credit(room("~/.codex-3"), 0)}, "codex",
			texts{"room 3/3 · 3 resets on 2 accounts", "room 3/3 · 3 resets", "room 3/3·3r"},
			texts{"room 3/3 · 3 resets on 2 accounts", "room 3/3 · 3 resets", "room 3/3·3r"}, ToneNone},
		{"no room, one unknown", []ProviderLimits{spent("~/.codex", 72*h), unread}, "codex",
			texts{"room 0/2 ?1 · next Codex 1 3d (Dec 12 13:00)", "room 0/2 ?1 · next Codex 1 3d", "next 3d"},
			texts{"room 0/2 ?1 · next Codex 1 3d (Dec 12 13:00)", "room 0/2 ?1 · next Codex 1 3d", "next 3d"}, ToneWarn},
		{"all limited, one return unknown", []ProviderLimits{spent("~/.codex", h), readAccount("~/.codex-2", LimitOut)}, "codex",
			texts{"room 0/2 · next Codex 1 1h (14:00)", "room 0/2 · next Codex 1 1h", "next 1h"},
			texts{"room 0/2 · next Codex 1 1h (14:00)", "room 0/2 · next Codex 1 1h", "next 1h"}, ToneBad},
	} {
		t.Run(c.name, func(t *testing.T) {
			accounts := Accounts(c.in, accountsNow)
			for timed, want := range map[bool]texts{false: c.alone, true: c.beside} {
				for tier, want := range want {
					got, tone := ResetsText(accounts, c.engine, timed, StatusTier(tier), accountsNow, false)
					wantTone := c.tone
					if want == "" {
						wantTone = ToneNone
					}
					if got != want || tone != wantTone {
						t.Errorf("tier %d, limits timed %v: %q %q, want %q %q", tier, timed, got, tone, want, wantTone)
					}
					if strings.Contains(got, "/.") {
						t.Errorf("tier %d names a folder: %q", tier, got)
					}
					plain, _ := ResetsText(accounts, c.engine, timed, StatusTier(tier), accountsNow, true)
					if strings.ContainsFunc(plain, func(r rune) bool { return r > 127 }) {
						t.Errorf("tier %d is not ASCII: %q", tier, plain)
					}
				}
			}
		})
	}
	accounts := Accounts(five, accountsNow)
	if got, _ := ResetsText(accounts, "codex", false, StatusMedium, accountsNow, true); got != "room 3/5 - next dev~@example.com 1h05m - 2 resets" {
		t.Errorf("ASCII medium: %q", got)
	}
	if got, _ := ResetsText(accounts, "codex", false, StatusShort, accountsNow, true); got != "next 1h05m 2r" {
		t.Errorf("ASCII short: %q", got)
	}
}

func TestResetCreditsText(t *testing.T) {
	n := func(i int) *int { return &i }
	for _, c := range []struct {
		in   *int
		want string
	}{
		{nil, ""},
		{n(-1), ""},
		{n(0), ""},
		{n(1), "1 limit reset available. Use it in Codex with /usage."},
		{n(2), "2 limit resets available. Use one in Codex with /usage."},
	} {
		if got := ResetCreditsText(c.in); got != c.want {
			t.Errorf("got %q, want %q", got, c.want)
		}
	}
}

func TestLimitsText(t *testing.T) {
	at := func(in time.Duration, then int) []LimitReset {
		return []LimitReset{{At: accountsNow.Add(in), PercentLeft: then}}
	}
	five, week := at(65*time.Minute, 100), at(51*time.Hour, 100)
	rolled := []LimitRow{{Window: "5h", PercentLeft: 100, NotStarted: true}}
	fresh := []LimitRow{{Window: "5h", PercentLeft: 100, NotStarted: true, ResetsAt: accountsNow.Add(5 * time.Hour)}}
	other := []LimitRow{{Window: "5h", PercentLeft: 100, NotStarted: true, OtherModel: true}, limitRow("5h", 100, 2*time.Hour)}
	for _, c := range []struct {
		name                string
		m                   Marshal
		rows                []LimitRow
		full, medium, short string
	}{
		{"nothing known", Marshal{Limit5hPct: -1, WeeklyPct: -1}, nil, "", "", ""},
		{"both", Marshal{Limit5hPct: 58, WeeklyPct: 20, Limit5hResets: five, WeeklyResets: week}, nil,
			"5h 42% used (1h05m) · wk 80% used (2d3h)", "5h 42% used · wk 80% used", "wk 80% used"},
		{"5h is tighter", Marshal{Limit5hPct: 0, WeeklyPct: 20, Limit5hResets: five, WeeklyResets: week, LimitsStale: true}, nil,
			"5h 100% used (1h05m) · wk 80% used (2d3h) stale", "5h 100% used · wk 80% used stale", "5h 100% used stale"},
		{"weekly only, from its row", Marshal{Limit5hPct: -1, WeeklyPct: 20}, []LimitRow{limitRow("weekly", 20, 51*time.Hour)},
			"wk 80% used · resets 2d3h (Dec 11 16:00)", "wk 80% used", "wk 80% used"},
		{"reset time unknown", Marshal{Limit5hPct: 58, WeeklyPct: -1}, nil, "5h 42% used", "5h 42% used", "5h 42% used"},
		{"reset time is no real date", Marshal{Limit5hPct: 58, WeeklyPct: -1, Limit5hResets: []LimitReset{{At: time.Unix(accountsNow.UnixMilli(), 0)}}}, nil, "5h 42% used", "5h 42% used", "5h 42% used"},
		{"reset passed since the frame", Marshal{Limit5hPct: 58, WeeklyPct: 20, Limit5hResets: at(0, 100), WeeklyResets: week}, nil,
			"5h reset · awaiting reading · wk 80% used (2d3h)", "5h reset · awaiting reading · wk 80% used", "wk 80% used"},
		{"reset passed as the collector writes it", Marshal{Limit5hPct: 100, WeeklyPct: -1}, rolled,
			"5h reset · awaiting reading", "5h reset · awaiting reading", "5h reset · awaiting reading"},
		{"a new window that has not started", Marshal{Limit5hPct: 100, WeeklyPct: -1}, fresh, "5h 0% used", "5h 0% used", "5h 0% used"},
		{"another model's window is ignored", Marshal{Limit5hPct: 100, WeeklyPct: -1}, other, "5h 0% used · resets 2h (15:00)", "5h 0% used", "5h 0% used"},
	} {
		t.Run(c.name, func(t *testing.T) {
			for tier, want := range []string{c.full, c.medium, c.short} {
				got, timed := LimitsText(c.m, c.rows, StatusTier(tier), accountsNow, false)
				if got != want {
					t.Errorf("tier %d: %q, want %q", tier, got, want)
				}
				if has := strings.Contains(want, "("); timed != has {
					t.Errorf("tier %d: timed = %v for %q", tier, timed, want)
				}
				if got, _ := LimitsText(c.m, c.rows, StatusTier(tier), accountsNow, true); got != strings.ReplaceAll(want, "·", "-") {
					t.Errorf("tier %d in ASCII: %q", tier, got)
				}
			}
		})
	}
}

func TestLeft(t *testing.T) {
	for _, c := range []struct {
		in   time.Duration
		want string
	}{
		{-time.Hour, "now"},
		{0, "now"},
		{999 * time.Millisecond, "now"},
		{59 * time.Second, "<1m"},
		{60 * time.Second, "1m"},
		{59*time.Minute + 59*time.Second, "59m"},
		{time.Hour, "1h"},
		{65 * time.Minute, "1h05m"},
		{24*time.Hour - time.Second, "23h59m"},
		{24 * time.Hour, "1d"},
		{24*time.Hour + 59*time.Minute, "1d"},
		{99 * time.Hour, "4d3h"},
	} {
		if got := Left(accountsNow.Add(c.in), accountsNow); got != c.want {
			t.Errorf("Left(%v) = %q, want %q", c.in, got, c.want)
		}
	}
}

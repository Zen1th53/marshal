package tui

import (
	"strings"
	"testing"
	"time"

	"github.com/Zen1th53/marshal/internal/app"
	"github.com/Zen1th53/marshal/internal/board/vm"
	"github.com/Zen1th53/marshal/internal/store"
	"github.com/Zen1th53/marshal/internal/usage"
)

var cet = time.FixedZone("CET", 3600)

// limitsLiveNow is 19:37 on the live workstation run.
var limitsLiveNow = time.Date(2026, 11, 21, 19, 37, 0, 0, cet)

// liveQuotas is the reading behind the live Activity line "Limits: codex ~8%
// weekly (resets 21:52), ~98% 5h · agy Claude and GPT 0% weekly (resets 26
// Nov), Gemini 4 Argon 99% weekly · claude limit unknown".
func liveQuotas() map[string]usage.Quota {
	asOf := limitsLiveNow.Add(-2 * time.Minute)
	return map[string]usage.Quota{
		"codex": {Provider: "codex", Known: true, AsOf: asOf, Windows: []usage.Window{
			{Label: "5h", LeftPercent: 98, ResetsAt: time.Date(2026, 11, 21, 23, 10, 0, 0, cet)},
			{Label: "wk", LeftPercent: 8, ResetsAt: time.Date(2026, 11, 21, 21, 52, 0, 0, cet)},
		}},
		"agy": {Provider: "agy", Known: true, AsOf: asOf, Windows: []usage.Window{
			{Label: "Gemini wk", LeftPercent: 100, ResetsAt: time.Date(2026, 11, 26, 4, 51, 0, 0, time.UTC)},
			{Label: "Gemini 5h", LeftPercent: 100, ResetsAt: time.Date(2026, 11, 21, 22, 51, 0, 0, time.UTC)},
			{Label: "Claude and GPT wk", LeftPercent: 0, ResetsAt: time.Date(2026, 11, 26, 9, 32, 0, 0, cet)},
			{Label: "Claude and GPT 5h", LeftPercent: 40, ResetsAt: time.Date(2026, 11, 21, 21, 0, 0, 0, time.UTC)},
			{Label: "Gemini 4 Argon wk", LeftPercent: 99, ResetsAt: time.Date(2026, 11, 24, 23, 48, 0, 0, time.UTC)},
		}},
		"claude":   {Provider: "claude", Reason: usage.ReasonNotReported},
		"opencode": usage.Unexposed("opencode"),
	}
}

func liveLimitsIn(agyModel string) v2MarshalIn {
	verified := limitsLiveNow.Add(-time.Hour)
	return v2MarshalIn{
		Now:       limitsLiveNow,
		Quotas:    liveQuotas(),
		Installed: map[string]bool{"claude": true, "agy": true, "codex": true, "opencode": true},
		Providers: map[string]store.ProviderStatus{
			"agy":    {Provider: "agy", Model: agyModel, VerifiedAt: verified},
			"codex":  {Provider: "codex", Model: "gpt-5.5-codex", VerifiedAt: verified},
			"claude": {Provider: "claude", Model: "claude-opus-5-5", VerifiedAt: verified},
		},
	}
}

func limitsFor(t *testing.T, ls []vm.ProviderLimits, provider string) vm.ProviderLimits {
	t.Helper()
	for _, l := range ls {
		if l.Provider == provider {
			return l
		}
	}
	t.Fatalf("no limits for %s in %+v", provider, ls)
	return vm.ProviderLimits{}
}

func TestResetClockSaysTheDateOffToday(t *testing.T) {
	for _, c := range []struct {
		at   time.Time
		want string
	}{
		{time.Date(2026, 11, 21, 21, 52, 0, 0, cet), "21:52"},
		{time.Date(2026, 11, 21, 20, 52, 0, 0, time.UTC), "21:52"}, // read in the owner's zone
		{time.Date(2026, 11, 22, 9, 32, 0, 0, cet), "Nov 22 09:32"},
		{time.Date(2026, 11, 26, 9, 32, 0, 0, cet), "Nov 26 09:32"},
		{time.Date(2026, 11, 21, 23, 30, 0, 0, time.UTC), "Nov 22 00:30"}, // under a day away, but tomorrow
	} {
		if got := resetClock(c.at, limitsLiveNow); got != c.want {
			t.Errorf("resetClock(%v) = %q, want %q", c.at, got, c.want)
		}
	}
}

func TestLimitRowsCodexFiveHourAndWeekly(t *testing.T) {
	l := limitsFor(t, buildV2Limits(liveLimitsIn("gemini-4-argon-high")), "codex")
	if l.State != vm.LimitUsable || len(l.Rows) != 2 {
		t.Fatalf("codex = %+v", l)
	}
	five, week := l.Rows[0], l.Rows[1]
	if five.Family != "" || five.Window != "5h" || five.PercentLeft != 98 || five.Source != "codex session log" || five.Drives {
		t.Fatalf("5h row = %+v", five)
	}
	if week.Window != "weekly" || week.PercentLeft != 8 || !week.ResetsAt.Equal(time.Date(2026, 11, 21, 21, 52, 0, 0, cet)) || !week.Drives {
		t.Fatalf("weekly row = %+v; the tighter window drives", week)
	}
	if !week.ObservedAt.Equal(limitsLiveNow.Add(-2 * time.Minute)) {
		t.Fatalf("observed at %v", week.ObservedAt)
	}
}

// agy's Claude and GPT family is spent; its workers run Gemini 4 Argon,
// which has 99% of its week left. agy is usable, and the Workers row no
// longer says "at limit · 0% left".
func TestLimitRowsAgyPerFamily(t *testing.T) {
	in := liveLimitsIn("gemini-4-argon-high")
	l := limitsFor(t, buildV2Limits(in), "agy")
	if l.State != vm.LimitUsable || l.Model != "gemini-4-argon-high" || len(l.Rows) != 5 {
		t.Fatalf("agy = %+v", l)
	}
	byKey := map[string]vm.LimitRow{}
	for _, r := range l.Rows {
		byKey[r.Family+"|"+r.Window] = r
		if r.Source != "agy /usage" {
			t.Errorf("row source %q", r.Source)
		}
	}
	spent := byKey["Claude and GPT|weekly"]
	if spent.PercentLeft != 0 || spent.Drives || !spent.OtherModel || !spent.ResetsAt.Equal(time.Date(2026, 11, 26, 9, 32, 0, 0, cet)) {
		t.Fatalf("spent family row = %+v", spent)
	}
	argon := byKey["Gemini 4 Argon|weekly"]
	if argon.PercentLeft != 99 || !argon.Drives || argon.OtherModel {
		t.Fatalf("argon row = %+v; it is the Gemini model's tightest window", argon)
	}
	for _, w := range buildV2Workers(in) {
		if w.Provider == "agy" && (w.Tag == "at limit" || w.LeftPct != 99 || !strings.Contains(w.Detail, "Gemini 4 Argon weekly") || w.TagTone == vm.ToneWarn) {
			t.Fatalf("agy worker row = %+v; the spent family is not its workers' weekly figure", w)
		}
	}
	in.Probed = true
	in.Probe.Installed = in.Installed
	found := false
	for _, c := range buildV2Ready(in).Checks {
		if c.Label == "Workers" && strings.HasPrefix(c.Text, "agy") {
			found = true
			if c.Mark != "ok" || strings.Contains(c.Text, "weekly 0%") {
				t.Fatalf("agy readiness check = %+v", c)
			}
		}
	}
	if !found {
		t.Fatal("no agy readiness check")
	}
}

// The spent family keeps its reset date while Gemini remains usable.
func TestLimitRowsAgyOutForSpentFamily(t *testing.T) {
	in := liveLimitsIn("claude-opus-5-5-high")
	l := limitsFor(t, buildV2Limits(in), "agy")
	if l.State != vm.LimitUsable || !strings.Contains(l.Reason, "Claude and GPT weekly spent, resets Nov 26 09:32") {
		t.Fatalf("agy = %+v", l)
	}
	for _, r := range l.Rows {
		if want := r.Family == "Gemini" && r.Window == "5h"; r.Drives != want {
			t.Errorf("row %+v drives=%v, want %v", r, r.Drives, want)
		}
	}
	for _, w := range buildV2Workers(in) {
		if w.Provider == "agy" && (w.Tag != "ready" || w.LeftPct != 100 || !strings.Contains(w.Detail, "Gemini 5h")) {
			t.Fatalf("agy worker row = %+v; Gemini still has room", w)
		}
	}
}

func TestLimitRowsClaudeNotReported(t *testing.T) {
	l := limitsFor(t, buildV2Limits(liveLimitsIn("gemini-4-argon-high")), "claude")
	if len(l.Rows) != 1 {
		t.Fatalf("claude = %+v", l)
	}
	r := l.Rows[0]
	if r.PercentLeft != -1 || r.Source != "no limits reported" || !r.ResetsAt.IsZero() || r.Drives || r.Window != "" {
		t.Fatalf("claude row = %+v; a limit not reported is -1, never a number", r)
	}
	if l.State != vm.LimitUsable {
		t.Fatalf("claude state %q: a limit not reported does not stop dispatch", l.State)
	}
}

func TestLimitRowsOpencodeNotExposed(t *testing.T) {
	in := liveLimitsIn("gemini-4-argon-high")
	l := limitsFor(t, buildV2Limits(in), "opencode")
	if l.State != vm.LimitNotChecked || len(l.Rows) != 1 || l.Rows[0].PercentLeft != -1 || l.Rows[0].Source != "limits not reported" {
		t.Fatalf("opencode = %+v", l)
	}
	// Before the first reading every provider's limits are not checked,
	// except OpenCode's: since v0.9.0 it "shows one consistent statement"
	// (its subscription allowance is never a provider-wide Board limit).
	in.Quotas = nil
	for _, l := range buildV2Limits(in) {
		if l.Provider == "opencode" {
			if len(l.Rows) != 1 || l.Rows[0].Source != "limits not reported" || l.Rows[0].PercentLeft != -1 {
				t.Fatalf("opencode before a reading = %+v", l)
			}
			continue
		}
		if len(l.Rows) != 1 || l.Rows[0].Source != usage.CheckingLimits || l.Rows[0].PercentLeft != -1 {
			t.Fatalf("%s before a reading = %+v", l.Provider, l)
		}
	}
}

func TestLimitStatesForSignInAndInstall(t *testing.T) {
	in := liveLimitsIn("gemini-4-argon-high")
	in.Installed["opencode"] = false
	in.SignedOut = map[string]string{"codex": "codex is not signed in"}
	ls := buildV2Limits(in)
	if s := limitsFor(t, ls, "opencode").State; s != vm.LimitNotInstalled {
		t.Fatalf("opencode %q", s)
	}
	if c := limitsFor(t, ls, "codex"); c.State != vm.LimitNotSignedIn || c.Reason != "codex is not signed in" {
		t.Fatalf("codex %+v", c)
	}
}

// The dispatcher's hook reads the same per-family rule.
func TestModelLeftInPerFamily(t *testing.T) {
	var qs []usage.Quota
	for _, q := range liveQuotas() {
		qs = append(qs, q)
	}
	if left, ok := modelLeftIn(qs, "antigravity", "gemini-4-argon-high", limitsLiveNow); !ok || left != 99 {
		t.Fatalf("gemini = %d %v", left, ok)
	}
	if left, ok := modelLeftIn(qs, "agy", "claude-opus-5-5-high", limitsLiveNow); !ok || left != 0 {
		t.Fatalf("claude family = %d %v", left, ok)
	}
	if _, ok := modelLeftIn(qs, "agy", "mystery-model", limitsLiveNow); ok {
		t.Fatal("a model no family covers is unknown")
	}
	if left, ok := modelLeftIn(qs, "codex", "gpt-5.5-codex", limitsLiveNow); !ok || left != 8 {
		t.Fatalf("codex = %d %v", left, ok)
	}
	if _, ok := modelLeftIn(qs, "claude", "claude-opus-5-5", limitsLiveNow); ok {
		t.Fatal("claude's limit is not reported")
	}
}

// agy's limits report asked for authentication: agy is not signed in, not
// at a limit, and no sign-in URL reaches the Board.
func TestLimitsAgyNotSignedIn(t *testing.T) {
	in := liveLimitsIn("gemini-4-argon-high")
	in.Quotas["agy"] = usage.Quota{Provider: "agy", Reason: usage.ReasonNotSignedIn, Offer: []usage.ModelGroup{{Name: "Gemini 4", Offered: true}}}
	l := limitsFor(t, buildV2Limits(in), "agy")
	if l.State != vm.LimitNotSignedIn || !strings.Contains(l.Reason, "not signed in") || len(l.Rows) != 1 || l.Rows[0].Source != "sign in to agy" || l.Rows[0].PercentLeft != -1 {
		t.Fatalf("agy = %+v", l)
	}
	for _, w := range buildV2Workers(in) {
		if w.Provider == "agy" && w.Tag != "not signed in" {
			t.Fatalf("agy worker row = %+v", w)
		}
	}
}

// A retained reading whose 0% window has already reset must not keep the
// provider out: not in dispatch's hooks, not in the Board's state.
func TestResetWindowNeverDecidesDispatch(t *testing.T) {
	now := time.Now()
	q := usage.Quota{Provider: "codex", Known: true, Stale: true, Err: "The provider limit read timed out.",
		AsOf: now.Add(-2 * time.Hour), Windows: []usage.Window{
			{Label: "5h", LeftPercent: 0, ResetsAt: now.Add(-time.Minute)},
			{Label: "wk", LeftPercent: 60, ResetsAt: now.Add(48 * time.Hour)},
		}}
	w := &Workspace{}
	w.usage.quotas, w.usage.read = []usage.Quota{q}, true
	if left, ok := w.providerLeft("codex"); !ok || left != 60 {
		t.Fatalf("providerLeft = %d %v, want 60: the 0%% window reset", left, ok)
	}
	if left, ok, _ := w.providerModelLeft("codex", "gpt-5.5"); !ok || left != 60 {
		t.Fatalf("providerModelLeft = %d %v, want 60", left, ok)
	}
	in := liveLimitsIn("gemini-4-argon-high")
	in.Now = now
	in.Quotas["codex"] = q
	if p := in.provider("codex"); p.State == "limit" || p.Left != 60 {
		t.Fatalf("codex state %q left %d, want usable at 60%%", p.State, p.Left)
	}
}

// With no provider check running (MARSHAL_NO_USAGE_PROBES, or a process
// without the owner lock) installation comes from the PATH lookup the Board
// already has, never "Checking" forever.
func TestProviderFactsWithoutChecksUsePathLookup(t *testing.T) {
	in := liveLimitsIn("gemini-4-argon-high")
	in.Installed["opencode"] = false
	in.ChecksOff = true
	if f := in.providerFacts("codex"); f.Installation != "Yes" || !strings.Contains(f.Version, "off") {
		t.Fatalf("codex facts %+v, want installed with the metadata check off", f)
	}
	if f := in.providerFacts("opencode"); f.Installation != "No" {
		t.Fatalf("opencode facts %+v, want not installed", f)
	}
	in.ChecksOff = false
	if f := in.providerFacts("codex"); f.Installation != "Checking" {
		t.Fatalf("a check that will run still reads %q before it ends", f.Installation)
	}
}

func TestBoardLeavesResetSparkLimitUnknown(t *testing.T) {
	in := liveLimitsIn("")
	q := in.Quotas["codex"]
	q.Windows = []usage.Window{
		{Label: "5h", ResetsAt: in.Now.Add(time.Hour)},
		{Label: "Spark · 5h", LimitID: "spark", LimitModel: "gpt-5.3-codex-spark", ResetsAt: in.Now},
	}
	in.Quotas["codex"] = q
	if p := in.providerRunning("codex", "gpt-5.3-codex-spark"); p.Left != 100 || p.Window.LimitID != "spark" || p.State == "limit" {
		t.Fatalf("Spark inherited the main limit: %+v", p)
	}
}

func TestQuotaLookupsUseTheBoardAccount(t *testing.T) {
	w := &Workspace{}
	now := time.Now()
	w.usage.read = true
	w.usage.quotas = []usage.Quota{
		{Provider: "codex", Account: "named", Known: true, Windows: []usage.Window{{Label: "5h", ResetsAt: now.Add(time.Hour)}}},
		{Provider: "codex", Known: true, Windows: []usage.Window{{Label: "5h", ResetsAt: now.Add(time.Hour), LeftPercent: 80}}},
	}
	for _, left := range []func() (int, bool){
		func() (int, bool) { return w.providerLeft("codex") },
		func() (int, bool) {
			left, known, _ := w.providerModelLeft("codex", "gpt-5.5-codex")
			return left, known
		},
	} {
		if n, ok := left(); !ok || n != 80 {
			t.Errorf("quota lookup = %d, %v, want default account's 80%%", n, ok)
		}
	}
}

func TestBoardCodexSignOutInvalidatesEarlierQuota(t *testing.T) {
	in := liveLimitsIn("")
	in.Checks = map[string]app.ProviderCheck{"codex": {Auth: app.ProviderAuthObservation{
		Status: app.AuthStatusNotSignedIn, Source: "Codex login status", ObservedAt: in.Now,
	}}}
	if p := in.provider("codex"); p.State != "not signed in" || p.SignedIn || p.Left != -1 {
		t.Errorf("signed-out provider = %+v", p)
	}
	if got := in.providerFacts("codex"); got.SignIn != "No" {
		t.Errorf("signed-out facts = %+v", got)
	}
	for _, row := range limitsFor(t, buildV2Limits(in), "codex").Rows {
		if row.PercentLeft >= 0 {
			t.Errorf("signed-out quota still has figures: %+v", row)
		}
	}
	// A later sign-in and a new main report do not bring back the old
	// session's separately reported Spark bucket.
	signedOutAt := in.Now
	in.Now = in.Now.Add(time.Minute)
	in.Checks["codex"] = app.ProviderCheck{SignedOutAt: signedOutAt, Auth: app.ProviderAuthObservation{
		Status: app.AuthStatusSignedIn, Source: "Codex login status", ObservedAt: in.Now,
	}}
	q := in.Quotas["codex"]
	q.AsOf = in.Now
	q.Windows = []usage.Window{
		{Label: "5h", LeftPercent: 80, ObservedAt: in.Now, ResetsAt: in.Now.Add(time.Hour)},
		{Label: "Spark · 5h", LimitID: "spark", LimitModel: "gpt-5.3-codex-spark", ObservedAt: signedOutAt.Add(-time.Minute), ResetsAt: in.Now.Add(time.Hour)},
	}
	in.Quotas["codex"] = q
	if p := in.providerRunning("codex", "gpt-5.3-codex-spark"); p.State != "ready" || p.Left != -1 {
		t.Errorf("sign-in revived an earlier Spark figure: %+v", p)
	}

}

func TestCodexNamedBucketDoesNotOverrideProviderCooldown(t *testing.T) {
	in := liveLimitsIn("")
	status := in.Providers["codex"]
	status.LastLimitAt, status.LimitUntil = in.Now.Add(-time.Hour), in.Now.Add(time.Hour)
	in.Providers["codex"] = status
	q := in.Quotas["codex"]
	q.Windows = []usage.Window{{Label: "Spark · 5h", LimitID: "spark", LimitModel: "gpt-5.3-codex-spark", LeftPercent: 80, ResetsAt: in.Now.Add(time.Hour)}}
	in.Quotas["codex"] = q
	if p := in.providerRunning("codex", "gpt-5.3-codex-spark"); p.State != "limit" || !p.Until.Equal(status.LimitUntil) {
		t.Fatalf("Spark quota lifted the Codex cooldown: %+v", p)
	}
}

func TestMarshalShowsItsOwnUnexpiredCodexWindows(t *testing.T) {
	in := liveLimitsIn("")
	in.Probe.Lead = "codex"
	q := in.Quotas["codex"]
	q.Windows = []usage.Window{
		{Label: "5h", LeftPercent: 80, ResetsAt: in.Now.Add(time.Hour)},
		{Label: "Spark · 5h", LimitID: "spark", LimitModel: "gpt-5.3-codex-spark", ResetsAt: in.Now.Add(time.Hour)},
		{Label: "wk", LeftPercent: 20, ResetsAt: in.Now},
	}
	in.Quotas["codex"] = q
	if m := buildV2Marshal(in); m.Limit5hPct != 80 || m.WeeklyPct != 100 {
		t.Fatalf("Marshal limits = %+v", m)
	}
}

func TestArchitectureBuilderLimitsUseTheBoardReading(t *testing.T) {
	w := &Workspace{}
	w.v2m.at = time.Now()
	w.v2m.key = "\x00"
	w.usage.read = true
	w.usage.quotas = append(w.usage.quotas, dispatchAndExtra()[0])
	for _, q := range liveQuotas() {
		q.AsOf = time.Now()
		for i := range q.Windows {
			q.Windows[i].ResetsAt = q.AsOf.Add(time.Hour)
			q.Windows[i].ObservedAt = q.AsOf
		}
		w.usage.quotas = append(w.usage.quotas, q)
	}
	limits := w.architectureReviewHooks().BuilderLimits()
	if limits["codex"] != "8% left" || limits["agy"] != "0% left" || limits["opencode"] != "limits not reported" {
		t.Fatalf("picker limits from the Board's snapshot: %v", limits)
	}
}

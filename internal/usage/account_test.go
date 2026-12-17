package usage

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"
)

func TestMaskEmail(t *testing.T) {
	for in, want := range map[string]string{
		"developer@example.com": "dev…@example.com",
		"devon@example.com":     "dev…@example.com",
		"test@example.com":      "t…@example.com",
		"dev@example.com":       "d…@example.com",
		"ab@example.com":        "a…@example.com",
		"a@example.com":         "…@example.com",
		" Dev@Example.COM ":     "d…@example.com",
		"ünïcode@example.com":   "ünï…@example.com",
		"":                      "",
		"no-at":                 "",
		"@example.com":          "",
		"dev@":                  "",
		"a@b@example.com":       "",
	} {
		got := MaskEmail(in)
		if got != want {
			t.Errorf("MaskEmail(%q) = %q, want %q", in, got, want)
		}
		if in != "" && got == in {
			t.Errorf("MaskEmail(%q) returned its input", in)
		}
	}
}

func TestPlanLabel(t *testing.T) {
	for _, c := range []struct{ provider, raw, want string }{
		{"codex", "team", "Team"},
		{"codex", "plus", "Plus"},
		{"codex", "free", "Free"},
		{"codex", "self_serve_business_prolite", "Self serve business prolite"},
		{"claude", "claude_max", "Max"},
		{"claude", "claude_pro", "Pro"},
		{"codex", "unknown", ""},
		{"codex", "", ""},
		{"codex", "<b>pro</b>\n", "Bprob"},
	} {
		if got := PlanLabel(c.provider, c.raw); got != c.want {
			t.Errorf("PlanLabel(%q, %q) = %q, want %q", c.provider, c.raw, got, c.want)
		}
	}
}

// fakeIDToken is a JWT-shaped token whose claims name email and plan. It is
// not signed: nothing reads it but the Board's label.
func fakeIDToken(email, plan string, until any) string {
	auth := map[string]any{"chatgpt_plan_type": plan}
	if until != nil {
		auth["chatgpt_subscription_active_until"] = until
	}
	claims, _ := json.Marshal(map[string]any{"email": email, "https://api.openai.com/auth": auth})
	return "eyJhbGciOiJub25lIn0." + base64.RawURLEncoding.EncodeToString(claims) + ".sig"
}

// writeCodexAuth writes a ChatGPT sign-in auth.json under home, with
// placeholder access and refresh tokens a leak check can look for.
func writeCodexAuth(t *testing.T, home, email, plan string, until any, lastRefresh time.Time) {
	t.Helper()
	if err := os.MkdirAll(home, 0o700); err != nil {
		t.Fatal(err)
	}
	raw, _ := json.Marshal(map[string]any{
		"auth_mode": "chatgpt", "OPENAI_API_KEY": nil, "last_refresh": lastRefresh.UTC().Format(time.RFC3339),
		"tokens": map[string]any{"access_token": "tok-LEAKCHECK-a", "refresh_token": "tok-LEAKCHECK-r",
			"id_token": fakeIDToken(email, plan, until), "account_id": "acct-LEAKCHECK"},
	})
	if err := os.WriteFile(filepath.Join(home, "auth.json"), raw, 0o600); err != nil {
		t.Fatal(err)
	}
}

func TestReadCodexAccount(t *testing.T) {
	home := t.TempDir()
	refreshed := now.Add(-time.Hour).Truncate(time.Second)
	writeCodexAuth(t, home, "developer@example.com", "team", now.Add(30*24*time.Hour).Format(time.RFC3339), refreshed)
	acct := readCodexAccount(home)
	if !acct.SignedIn || acct.APIKey || acct.Email != "dev…@example.com" || acct.Plan != "team" || !acct.PlanAt.Equal(refreshed) || acct.ActiveUntil.IsZero() {
		t.Fatalf("account = %+v", acct)
	}
	dump := fmt.Sprintf("%+v", acct)
	for _, leak := range []string{"tok-LEAKCHECK", "developer@", "eyJ"} {
		if strings.Contains(dump, leak) {
			t.Fatalf("account holds %q: %s", leak, dump)
		}
	}
	// An auth.json written before auth_mode existed: a decodable id_token
	// and no API key is a ChatGPT sign-in.
	legacy, _ := json.Marshal(map[string]any{"OPENAI_API_KEY": nil, "tokens": map[string]any{
		"access_token": "tok-LEAKCHECK-a", "id_token": fakeIDToken("developer@example.com", "plus", nil)}})
	if err := os.WriteFile(filepath.Join(home, "auth.json"), legacy, 0o600); err != nil {
		t.Fatal(err)
	}
	if acct := readCodexAccount(home); !acct.SignedIn || acct.Plan != "plus" || acct.Email != "dev…@example.com" {
		t.Fatalf("legacy account = %+v", acct)
	}
	// Epoch seconds are read too.
	writeCodexAuth(t, home, "developer@example.com", "team", now.Add(time.Hour).Unix(), refreshed)
	if acct := readCodexAccount(home); !acct.ActiveUntil.Equal(now.Add(time.Hour)) {
		t.Fatalf("epoch active_until = %v", acct.ActiveUntil)
	}
}

func TestReadCodexAccountRejects(t *testing.T) {
	write := func(t *testing.T, v map[string]any) string {
		home := t.TempDir()
		raw, _ := json.Marshal(v)
		if err := os.WriteFile(filepath.Join(home, "auth.json"), raw, 0o600); err != nil {
			t.Fatal(err)
		}
		return home
	}
	good := fakeIDToken("developer@example.com", "team", nil)
	cases := map[string]func(t *testing.T) string{
		"apikey mode": func(t *testing.T) string {
			return write(t, map[string]any{"auth_mode": "apikey", "OPENAI_API_KEY": "sk-LEAKCHECK", "tokens": map[string]any{"id_token": good}})
		},
		"api key set": func(t *testing.T) string {
			return write(t, map[string]any{"auth_mode": "chatgpt", "OPENAI_API_KEY": "sk-LEAKCHECK", "tokens": map[string]any{"id_token": good}})
		},
		"no id_token": func(t *testing.T) string {
			return write(t, map[string]any{"auth_mode": "chatgpt", "tokens": map[string]any{"access_token": "tok-LEAKCHECK-a"}})
		},
		"two-part token": func(t *testing.T) string {
			return write(t, map[string]any{"auth_mode": "chatgpt", "tokens": map[string]any{"id_token": "eyJhbGciOiJub25lIn0.e30"}})
		},
		"bad base64": func(t *testing.T) string {
			return write(t, map[string]any{"auth_mode": "chatgpt", "tokens": map[string]any{"id_token": "a.!!!not-base64!!!.c"}})
		},
		"symlinked auth.json": func(t *testing.T) string {
			real := write(t, map[string]any{"auth_mode": "chatgpt", "tokens": map[string]any{"id_token": good}})
			home := t.TempDir()
			if err := os.Symlink(filepath.Join(real, "auth.json"), filepath.Join(home, "auth.json")); err != nil {
				t.Skip("symlinks unavailable:", err)
			}
			return home
		},
		"larger than 1 MiB": func(t *testing.T) string {
			return write(t, map[string]any{"auth_mode": "chatgpt", "pad": strings.Repeat("x", codexAuthMaxBytes), "tokens": map[string]any{"id_token": good}})
		},
		"missing file": func(t *testing.T) string { return t.TempDir() },
	}
	for name, home := range cases {
		t.Run(name, func(t *testing.T) {
			acct := readCodexAccount(home(t))
			if acct.SignedIn || acct.Email != "" || acct.Plan != "" {
				t.Fatalf("account = %+v", acct)
			}
			if strings.Contains(fmt.Sprintf("%+v", acct), "LEAKCHECK") {
				t.Fatalf("account holds a secret: %+v", acct)
			}
		})
	}
}

func TestCodexHomes(t *testing.T) {
	user := t.TempDir()
	future := now.Add(30 * 24 * time.Hour).Format(time.RFC3339)
	for _, name := range []string{".codex", ".codex-2", ".codex-work", ".codexfoo"} {
		writeCodexAuth(t, filepath.Join(user, name), "dev@example.com", "team", future, now)
	}
	api := filepath.Join(user, ".codex-api")
	if err := os.MkdirAll(api, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(api, "auth.json"), []byte(`{"auth_mode":"apikey","OPENAI_API_KEY":"sk-LEAKCHECK"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(user, ".codex-empty"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(filepath.Join(user, ".codex-2"), filepath.Join(user, ".codex-link")); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(user, ".codex-3"), []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	homes := CodexHomes(user, filepath.Join(user, ".codex"))
	var labels []string
	for i, h := range homes {
		labels = append(labels, h.Label)
		if h.Active != (i == 0) {
			t.Errorf("home %s active = %v", h.Label, h.Active)
		}
		if !filepath.IsAbs(h.Dir) {
			t.Errorf("home %s dir %q is not absolute", h.Label, h.Dir)
		}
	}
	if want := []string{"~/.codex", "~/.codex-2", "~/.codex-work"}; !reflect.DeepEqual(labels, want) {
		t.Fatalf("labels = %q, want %q", labels, want)
	}
}

func TestCodexHomesActiveOverride(t *testing.T) {
	tmp := t.TempDir()
	user := filepath.Join(tmp, "home")
	writeCodexAuth(t, filepath.Join(user, ".codex"), "dev@example.com", "plus", nil, now)
	work := filepath.Join(tmp, "elsewhere", "work")
	if err := os.MkdirAll(work, 0o700); err != nil {
		t.Fatal(err)
	}
	homes := CodexHomes(user, work)
	if len(homes) != 2 || !homes[0].Active || homes[0].Label != "work" || strings.Contains(homes[0].Label, "/") {
		t.Fatalf("homes = %+v", homes)
	}
	if homes[1].Active || homes[1].Label != "~/.codex" {
		t.Fatalf("~/.codex is not listed as an extra: %+v", homes)
	}
}

// rolloutLine is one session log token_count record at at, naming plan.
func rolloutLine(at time.Time, used float64, resets time.Time, plan string) string {
	planField := ""
	if plan != "" {
		planField = fmt.Sprintf(`,"plan_type":%q`, plan)
	}
	return fmt.Sprintf(`{"timestamp":%q,"type":"event_msg","payload":{"type":"token_count","rate_limits":{"limit_id":"codex","primary":{"used_percent":%g,"window_minutes":300,"resets_at":%d}%s}}}`+"\n",
		at.UTC().Format(time.RFC3339), used, resets.Unix(), planField)
}

func placeRollout(t *testing.T, home string, at time.Time, line string) {
	t.Helper()
	place(t, filepath.Join(home, "sessions"), at.UTC().Format("2006/01/02"), "rollout-"+at.UTC().Format("2006-01-02T15-04-05")+"-s.jsonl", []byte(line), at)
}

// The .codex-plus case: a home whose id_token still says "plus" from a
// subscription that ended, while its newest session log says "free".
func TestCodexPlanPrecedence(t *testing.T) {
	day := func(d int) time.Time { return time.Date(2026, 12, d, 12, 0, 0, 0, time.UTC) }
	at := day(7)
	t.Run("expired token, newer rollout", func(t *testing.T) {
		fakeCodexLimits(t, nil)
		home := t.TempDir()
		writeCodexAuth(t, home, "dev@example.com", "plus", "2026-11-26T00:00:00Z", time.Date(2026, 11, 26, 0, 0, 0, 0, time.UTC))
		placeRollout(t, home, day(5), rolloutLine(day(5), 10, day(5).Add(time.Hour), "free"))
		q := ReadCodexLimits(at, home)
		if q.Plan != "Free" || !q.PlanAsOf.Equal(day(5)) || !q.Known || len(q.Windows) != 1 || !resetWindow(q.Windows[0], day(5).Add(time.Hour)) {
			t.Fatalf("quota = %+v", q)
		}
	})
	t.Run("newer app-server plan", func(t *testing.T) {
		fakeCodexLimits(t, func(context.Context, string) (codexRateLimitsResponse, error) {
			r := codexResponse(20, at.Add(time.Hour))
			pro := "pro"
			r.RateLimits.PlanType = &pro
			return r, nil
		})
		home := t.TempDir()
		writeCodexAuth(t, home, "dev@example.com", "plus", "2026-11-26T00:00:00Z", time.Date(2026, 11, 26, 0, 0, 0, 0, time.UTC))
		placeRollout(t, home, day(5), rolloutLine(day(5), 10, day(5).Add(time.Hour), "free"))
		if _, err := RefreshCodexLimits(context.Background(), home, at); err != nil {
			t.Fatal(err)
		}
		if q := ReadCodexLimits(at, home); q.Plan != "Pro" || !q.PlanAsOf.Equal(at) {
			t.Fatalf("quota = %+v", q)
		}
	})
	t.Run("active token only", func(t *testing.T) {
		fakeCodexLimits(t, nil)
		home := t.TempDir()
		writeCodexAuth(t, home, "dev@example.com", "team", at.Add(24*time.Hour).Format(time.RFC3339), day(1))
		if q := ReadCodexLimits(at, home); q.Plan != "Team" || !q.PlanAsOf.Equal(day(1)) || q.Email != "d…@example.com" {
			t.Fatalf("quota = %+v", q)
		}
	})
	t.Run("expired token only", func(t *testing.T) {
		fakeCodexLimits(t, nil)
		home := t.TempDir()
		writeCodexAuth(t, home, "dev@example.com", "team", at.Add(-time.Hour).Format(time.RFC3339), day(1))
		if q := ReadCodexLimits(at, home); q.Plan != "" || !q.PlanAsOf.IsZero() {
			t.Fatalf("quota = %+v", q)
		}
	})
	t.Run("expired token newer than rollout", func(t *testing.T) {
		// The ended subscription is the newest word: the older rollout's
		// plan does not come back.
		fakeCodexLimits(t, nil)
		home := t.TempDir()
		writeCodexAuth(t, home, "dev@example.com", "team", at.Add(-time.Hour).Format(time.RFC3339), day(6))
		placeRollout(t, home, day(5), rolloutLine(day(5), 10, day(5).Add(time.Hour), "plus"))
		if q := ReadCodexLimits(at, home); q.Plan != "" {
			t.Fatalf("quota = %+v", q)
		}
	})
}

func TestCodexAppServerPlanIsIndependentOfWindows(t *testing.T) {
	team := "team"
	first := now.Add(-CodexAppServerEvery)
	fakeCodexLimits(t, func(_ context.Context, _ string) (codexRateLimitsResponse, error) {
		return codexResponse(20, now.Add(time.Hour)), nil
	})
	home := t.TempDir()
	tokenAt := first.Add(-time.Minute)
	writeCodexAuth(t, home, "developer@example.com", "plus", nil, tokenAt)
	if _, err := RefreshCodexLimits(t.Context(), home, first); err != nil {
		t.Fatal(err)
	}
	q := ReadCodexLimits(now, home)
	if q.Plan != "Plus" || !q.PlanAsOf.Equal(tokenAt) {
		t.Fatalf("windows-only app-server reply displaced the token plan: %+v", q)
	}
	codexFetch = func(context.Context, string) (codexRateLimitsResponse, error) {
		return codexRateLimitsResponse{RateLimits: &codexRateLimitSnapshot{PlanType: &team}}, nil
	}
	if changed, err := RefreshCodexLimits(t.Context(), home, now); !changed || err == nil {
		t.Fatalf("plan-only refresh changed=%v, error=%v, want a recorded quota failure", changed, err)
	}
	q = ReadCodexLimits(now, home)
	if q.Plan != "Team" || !q.PlanAsOf.Equal(now) || !q.AsOf.Equal(first) || !q.Known || !q.Stale {
		t.Fatalf("plan-only app-server reply changed the age or lost figures: %+v", q)
	}
}

func TestCodexRolloutPlanSurvivesStale(t *testing.T) {
	dir := t.TempDir()
	at := now.Add(-48 * time.Hour)
	place(t, dir, at.Format("2006/01/02"), "rollout-old.jsonl", []byte(rolloutLine(at, 10, at.Add(time.Hour), "free")), at)
	q := readCodex(now, dir)
	if q.Reason != "" || !q.Known || !q.Stale || len(q.Windows) != 1 || !resetWindow(q.Windows[0], at.Add(time.Hour)) || q.Plan != "free" || !q.PlanAsOf.Equal(at.Truncate(time.Second)) {
		t.Fatalf("quota = %+v", q)
	}
}

func TestRefreshCodexLimitsCachesPlanOnly(t *testing.T) {
	fakeCodexLimits(t, func(context.Context, string) (codexRateLimitsResponse, error) {
		r := codexResponse(20, now.Add(time.Hour))
		team := "team"
		r.RateLimits.PlanType = &team
		return r, nil
	})
	home := t.TempDir()
	writeCodexAuth(t, home, "developer@example.com", "plus", nil, now.Add(-time.Hour))
	if _, err := RefreshCodexLimits(context.Background(), home, now); err != nil {
		t.Fatal(err)
	}
	abs, _ := codexHomeDir(home)
	path, err := codexLimitsFile(abs)
	if err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	cache := string(data)
	if !strings.Contains(cache, `"plan":"team"`) {
		t.Fatalf("record = %s", cache)
	}
	for _, leak := range []string{"@", "tok-", "eyJ"} {
		if strings.Contains(cache, leak) {
			t.Fatalf("record holds %q: %s", leak, cache)
		}
	}
	if q := ReadCodexLimits(now, home); q.Plan != "Team" {
		t.Fatalf("quota = %+v", q)
	}
}

func TestReadCodexLimitsNoPathInAccount(t *testing.T) {
	fakeCodexLimits(t, nil)
	home := t.TempDir()
	writeCodexAuth(t, home, "developer@example.com", "team", nil, now)
	placeRollout(t, home, now.Add(-time.Minute), rolloutLine(now.Add(-time.Minute), 10, now.Add(time.Hour), "team"))
	q := ReadCodexLimits(now, home)
	if !q.Known || q.Account != "" || q.Label != "" {
		t.Fatalf("quota = %+v", q)
	}
	real, _ := filepath.EvalSymlinks(home)
	assertNoString(t, reflect.ValueOf(q), home, real, "developer@", "tok-LEAKCHECK")
}

// assertNoString fails when any string field of v, at any depth, contains
// one of bad.
func assertNoString(t *testing.T, v reflect.Value, bad ...string) {
	t.Helper()
	switch v.Kind() {
	case reflect.String:
		for _, b := range bad {
			if b != "" && strings.Contains(v.String(), b) {
				t.Fatalf("a field holds %q: %q", b, v.String())
			}
		}
	case reflect.Struct:
		for i := 0; i < v.NumField(); i++ {
			assertNoString(t, v.Field(i), bad...)
		}
	case reflect.Slice, reflect.Array:
		for i := 0; i < v.Len(); i++ {
			assertNoString(t, v.Index(i), bad...)
		}
	case reflect.Pointer, reflect.Interface:
		if !v.IsNil() {
			assertNoString(t, v.Elem(), bad...)
		}
	}
}

func TestReadClaudeAccountPlan(t *testing.T) {
	write := func(t *testing.T, v any) string {
		path := filepath.Join(t.TempDir(), ".claude.json")
		raw, _ := json.Marshal(v)
		if err := os.WriteFile(path, raw, 0o600); err != nil {
			t.Fatal(err)
		}
		return path
	}
	fetched := now.Add(-time.Hour).Truncate(time.Millisecond)
	account := map[string]any{"emailAddress": "fixture@example.com", "planDisplayName": "Max",
		"organizationType": "claude_pro", "organizationRateLimitTier": "default_claude_max_20x",
		"profileFetchedAt": fetched.UnixMilli(), "displayName": "Fixture Person", "organizationName": "Fixture Org"}
	path := write(t, map[string]any{"oauthAccount": account})
	if email, plan, at := readClaudeAccount(path); email != "fix…@example.com" || plan != "Max" || !at.Equal(fetched) {
		t.Fatalf("account = %q %q %v", email, plan, at)
	}
	delete(account, "planDisplayName")
	if _, plan, _ := readClaudeAccount(write(t, map[string]any{"oauthAccount": account})); plan != "Pro" {
		t.Fatalf("organizationType plan = %q", plan)
	}
	delete(account, "organizationType")
	if _, plan, _ := readClaudeAccount(write(t, map[string]any{"oauthAccount": account})); plan != "Default claude max 20x" {
		t.Fatalf("tier plan = %q", plan)
	}
	if email, plan, _ := readClaudeAccount(write(t, map[string]any{"numStartups": 3})); email != "" || plan != "" {
		t.Fatalf("no oauthAccount = %q %q", email, plan)
	}

	// No cachedUsageUtilization: the figures come from the recorded event,
	// and the quota still names the plan and the masked email.
	account["planDisplayName"] = "Max"
	file := write(t, map[string]any{"oauthAccount": account})
	events := filepath.Join(t.TempDir(), "private", "claude-rate-limit.json")
	recordClaudeRateLimitAt([]byte(fmt.Sprintf(`{"type":"rate_limit_event","rate_limit_info":{"unifiedWindows":{"five_hour":{"utilization":0.4,"resetsAt":%d}}}}`, now.Add(time.Hour).Unix())), now.Add(-time.Minute), events)
	q := readClaudeWithEvents(now, file, events)
	if !q.Known || q.Plan != "Max" || q.Email != "fix…@example.com" {
		t.Fatalf("quota = %+v", q)
	}
	assertNoString(t, reflect.ValueOf(q), "fixture@", "Fixture Person", "Fixture Org")
}

func TestDispatchQuota(t *testing.T) {
	qs := []Quota{
		{Provider: "codex", Account: "~/.codex-2", Label: "~/.codex-2"},
		{Provider: "claude"},
		{Provider: "codex", Plan: "Team"},
		{Provider: "codex", Account: "~/.codex-work"},
		{Provider: "agy", Account: "other"},
		{Provider: "agy", Account: "second"},
	}
	if q, ok := DispatchQuota(qs, "codex"); !ok || q.Account != "" || q.Plan != "Team" {
		t.Fatalf("codex dispatch = %+v", q)
	}
	// An extra account never stands in for the dispatch account.
	if q, ok := DispatchQuota(qs, "agy"); ok {
		t.Fatalf("agy dispatch = %+v", q)
	}
	if _, ok := DispatchQuota(qs, "opencode"); ok {
		t.Fatal("opencode has no quota")
	}
	got := DispatchQuotas(qs)
	if len(got) != 2 || got[0].Provider != "codex" || got[0].Account != "" || got[0].Plan != "Team" || got[1].Provider != "claude" {
		t.Fatalf("dispatch quotas = %+v", got)
	}
}

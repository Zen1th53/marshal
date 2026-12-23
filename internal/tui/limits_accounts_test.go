package tui

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/Zen1th53/marshal/internal/app"
	"github.com/Zen1th53/marshal/internal/board/vm"
	"github.com/Zen1th53/marshal/internal/marshal"
	"github.com/Zen1th53/marshal/internal/usage"
	"github.com/Zen1th53/marshal/internal/viewdata"
	"github.com/Zen1th53/marshal/internal/webboard"
)

// accountsNow is the wall clock: providerLeft and the scan read it.
var accountsNow = time.Now().UTC().Truncate(time.Second)

// dispatchAndExtra is the dispatch Codex account with 80% left and an extra
// home with none, listed first so a first-match reader would pick it.
func dispatchAndExtra() []usage.Quota {
	extra := usage.Quota{Provider: "codex", Account: "~/.codex-2", Label: "~/.codex-2", Plan: "Team", Email: "dev…@example.com",
		Known: true, AsOf: accountsNow, From: "codex session log",
		Windows: []usage.Window{{Label: "5h", LeftPercent: 0, ResetsAt: accountsNow.Add(2 * time.Hour)}}}
	active := usage.Quota{Provider: "codex", Label: "~/.codex", Plan: "Plus", Email: "d…@example.com",
		Known: true, AsOf: accountsNow, From: "codex session log",
		Windows: []usage.Window{{Label: "5h", LeftPercent: 80, ResetsAt: accountsNow.Add(time.Hour)}}}
	return []usage.Quota{extra, active}
}

func TestLimitRowsCarryAccountIdentity(t *testing.T) {
	qs := dispatchAndExtra()
	in := v2MarshalIn{Now: accountsNow, Quotas: map[string]usage.Quota{"codex": qs[1]}, QuotaAccounts: qs}
	var codex []vm.ProviderLimits
	for _, l := range buildV2Limits(in) {
		if l.Provider == "codex" {
			codex = append(codex, l)
		} else if !l.Dispatch {
			t.Errorf("%s's only row is not the dispatch account", l.Provider)
		}
	}
	if len(codex) != 2 {
		t.Fatalf("codex rows = %+v", codex)
	}
	if !codex[0].Dispatch || codex[0].Label != "~/.codex" || codex[0].Plan != "Plus" || codex[0].Email != "d…@example.com" {
		t.Fatalf("dispatch row = %+v", codex[0])
	}
	if codex[1].Dispatch || codex[1].Label != "~/.codex-2" || codex[1].Plan != "Team" || codex[1].Email != "dev…@example.com" || codex[1].Account != "~/.codex-2" {
		t.Fatalf("extra row = %+v", codex[1])
	}
}

// Each account carries its own reset count and usage permission; a value
// Codex did not give stays unknown, never 0 or false.
func TestLimitRowsCarryResetCredits(t *testing.T) {
	credits, allowed := 2, false
	extra, only := dispatchAndExtra()[0], dispatchAndExtra()[1]
	reported := func(q usage.Quota) usage.Quota {
		q.ResetCredits, q.UsageAllowed = &credits, &allowed
		return q
	}
	for _, c := range []struct {
		name     string
		accounts []usage.Quota // the account in use is last
		want     []string      // the account in use is first
	}{
		// One account is not named; its values are still carried.
		{"one account", []usage.Quota{reported(only)}, []string{" 2 false"}},
		{"one account, not reported", []usage.Quota{only}, []string{" unknown unknown"}},
		{"another home", []usage.Quota{reported(extra), only}, []string{"~/.codex unknown unknown", "~/.codex-2 2 false"}},
	} {
		t.Run(c.name, func(t *testing.T) {
			in := v2MarshalIn{Now: accountsNow, QuotaAccounts: c.accounts,
				Quotas: map[string]usage.Quota{"codex": c.accounts[len(c.accounts)-1]}}
			var got []string
			for _, l := range buildV2Limits(in) {
				credits, allowed := "unknown", "unknown"
				if l.ResetCredits != nil {
					credits = fmt.Sprint(*l.ResetCredits)
				}
				if l.UsageAllowed != nil {
					allowed = fmt.Sprint(*l.UsageAllowed)
				}
				if l.Provider == "codex" {
					got = append(got, l.Label+" "+credits+" "+allowed)
				} else if credits != "unknown" || allowed != "unknown" {
					t.Errorf("%s has values nothing reported", l.Provider)
				}
			}
			if !slices.Equal(got, c.want) {
				t.Errorf("accounts = %q, want %q", got, c.want)
			}
		})
	}
}

func TestDispatchReadersIgnoreExtraHomes(t *testing.T) {
	qs := dispatchAndExtra()
	w := usageWorkspaceAccounts(qs)
	if left, ok := w.providerLeft("codex"); !ok || left != 80 {
		t.Errorf("providerLeft = %d %v, want 80", left, ok)
	}
	if left, ok := modelLeftIn(qs, "codex", "gpt-5", accountsNow); !ok || left != 80 {
		t.Errorf("modelLeftIn = %d %v, want 80", left, ok)
	}
	if q, ok := quotaForDisplay(qs, "codex", accountsNow); !ok || q.Account != "" || q.Plan != "Plus" {
		t.Errorf("quotaForDisplay = %+v", q)
	}
	var z v2Pause
	z.tasks = []marshal.Task{{Worker: "codex", PlanTaskID: "t1"}}
	var card vm.Paused
	w.quotaPause(&z, &card, qs, accountsNow)
	if !z.until.Equal(accountsNow.Add(time.Hour)) {
		t.Errorf("pause resets at %v, want the dispatch account's %v", z.until, accountsNow.Add(time.Hour))
	}
	limits, err := defaultScanLimits(context.Background(), w)
	if err != nil {
		t.Fatal(err)
	}
	if len(limits) != 1 || limits[0].Provider != "codex" || limits[0].LeftPercent != 80 {
		t.Errorf("scan limits = %+v", limits)
	}
	in := w.v2MarshalModelIn(accountsNow)
	if q := in.Quotas["codex"]; q.Account != "" || q.Plan != "Plus" {
		t.Errorf("v2MarshalModelIn codex = %+v", q)
	}
}

// Before the dispatch home's first read only an extra home has published:
// the dispatch readers say codex is unknown, and the extra home is never
// marked as the account workers run with.
func TestExtraHomeAloneIsNotDispatch(t *testing.T) {
	qs := dispatchAndExtra()[:1]
	w := usageWorkspaceAccounts(qs)
	if left, ok := w.providerLeft("codex"); ok {
		t.Errorf("providerLeft = %d from the extra home", left)
	}
	if _, ok := quotaForDisplay(qs, "codex", accountsNow); ok {
		t.Error("quotaForDisplay used the extra home")
	}
	in := v2MarshalIn{Now: accountsNow, Quotas: map[string]usage.Quota{}, QuotaAccounts: qs}
	for _, q := range usage.DispatchQuotas(qs) {
		in.Quotas[q.Provider] = q
	}
	for _, l := range buildV2Limits(in) {
		if l.Provider != "codex" {
			continue
		}
		if l.Dispatch && (l.Account != "" || l.Plan != "" || len(l.Rows) != 1 || l.Rows[0].PercentLeft != -1) {
			t.Errorf("dispatch row shows another account: %+v", l)
		}
		if l.Account == "~/.codex-2" && l.Dispatch {
			t.Errorf("the extra home is marked dispatch: %+v", l)
		}
	}
}

func usageWorkspaceAccounts(qs []usage.Quota) *Workspace {
	w := &Workspace{}
	w.usage.quotas, w.usage.read = qs, true
	return w
}

func TestProvidersViewShowsCodexHomeWithoutEmail(t *testing.T) {
	qs := dispatchAndExtra()
	longHome := "~/.codex-" + strings.Repeat("長", 40)
	qs = append(qs, usage.Quota{Provider: "codex", Account: longHome, Label: longHome, Plan: "Pro"})
	visual := boardVisual{now: accountsNow, theme: NewTheme(ThemeNoColor, true, true)}
	rows, _ := visual.providerLines(providerPaint{
		Snap:     providerSnapshot{Loaded: true, Providers: []viewdata.ProviderStatus{{Provider: "codex"}}},
		Quotas:   map[string]usage.Quota{"codex": qs[1]},
		Accounts: qs,
		Selected: "codex",
	}, 80)
	text := StripANSI(strings.Join(rows, "\n"))
	actions := slices.IndexFunc(rows, func(row string) bool { return strings.Contains(row, "[r] route around") })
	head := slices.IndexFunc(rows, func(row string) bool { return strings.HasPrefix(row, "CODEX HOMES ") })
	if actions < 0 || head < actions+4 || head+5 != len(rows) ||
		strings.TrimSpace(rows[actions+1]) != "" || !strings.Contains(rows[actions+2], "codex is installed") ||
		strings.TrimSpace(rows[head-1]) != "" {
		t.Fatalf("Providers view lacks separate actions, status and homes:\n%s", text)
	}
	table := rows[head+1:]
	for _, column := range [][]string{
		{"home", "~/.codex", "~/.codex-2", "~/.codex-"},
		{"plan", "Plus", "Team", "Pro"},
		{"limit", "5h 80% left", "5h 0% left", "codex's usage"},
		{"note", "dispatch", "display only", "display only"},
	} {
		start := strings.Index(table[0], column[0])
		for i, value := range column[1:] {
			pos := strings.Index(table[i+1], value)
			if pos < 0 || start < 0 || VisibleLen(table[i+1][:pos]) != start {
				t.Errorf("%q is misaligned under %q: %s", value, column[0], table[i+1])
			}
		}
	}
	if !strings.Contains(table[3], "長…") {
		t.Errorf("long home was not truncated with an ellipsis: %s", table[3])
	}
	for _, row := range table {
		if VisibleLen(row) != 80 {
			t.Errorf("home row has width %d: %s", VisibleLen(row), row)
		}
	}
	in := v2MarshalIn{Now: accountsNow, Quotas: map[string]usage.Quota{"codex": qs[1]}, QuotaAccounts: qs}
	var lines []string
	for _, l := range readyPageLines(visual, vm.Board{Limits: buildV2Limits(in)}, accountsNow) {
		lines = append(lines, l.text)
	}
	page := strings.Join(lines, "\n")
	if !strings.Contains(page, "limits codex ~/.codex-2 · Team") {
		t.Errorf("PROVIDERS lines miss the extra account:\n%s", page)
	}
	if strings.Contains(text+page, "@example.com") {
		t.Error("an email was shown")
	}
}

// The selected provider's own account is named even when it has no known
// window yet: Claude on Max before it has reported its usage.
func TestProvidersViewNamesAccountWithoutWindow(t *testing.T) {
	claude := usage.Quota{Provider: "claude", Plan: "Max", Email: "dev…@example.com", Reason: usage.ReasonNotReported}
	visual := boardVisual{now: accountsNow, theme: NewTheme(ThemeNoColor, true, true)}
	rows, _ := visual.providerLines(providerPaint{
		Snap:     providerSnapshot{Loaded: true, Providers: []viewdata.ProviderStatus{{Provider: "claude"}}},
		Quotas:   map[string]usage.Quota{"claude": claude},
		Accounts: []usage.Quota{claude},
		Selected: "claude",
	}, 160)
	text := StripANSI(strings.Join(rows, "\n"))
	if !strings.Contains(text, "Max · dev…@example.com") {
		t.Fatalf("Providers view lost the account without a window:\n%s", text)
	}
}

// The vitals row names the dispatch account's plan, as the Web header does.
func TestVitalsShowDispatchPlan(t *testing.T) {
	qs := dispatchAndExtra()
	visual := boardVisual{now: accountsNow, theme: NewTheme(ThemeNoColor, true, true), vitals: vitalsData{
		read: true, quotas: qs, installed: map[string]bool{"codex": true},
	}}
	line, _ := visual.vitalsLine(175)
	if text := StripANSI(line); !strings.Contains(text, "codex Plus ") || strings.Contains(text, "Team") {
		t.Fatalf("vitals miss the dispatch plan: %s", text)
	}
}

func TestUsageKeyChangesWithPlan(t *testing.T) {
	qs := dispatchAndExtra()
	before := usageKey(qs, accountsNow)
	qs[1].Plan = "Pro"
	if usageKey(qs, accountsNow) == before {
		t.Fatal("a plan change did not change the repaint key")
	}
}

// End to end: a Codex home with tokens and a full email in auth.json, read
// by the quota jobs, collected for the Board and encoded for the Web Board,
// shows the label without emails, tokens or the home’s path.
func TestLimitsFrameLeaksNoSecret(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("CODEX_HOME", "")
	t.Setenv("XDG_CACHE_HOME", t.TempDir())
	t.Setenv("MARSHAL_NO_USAGE_PROBES", "1")
	now := time.Now()
	// A home named after its account uses a redacted label.
	for _, name := range []string{".codex", ".codex-2", ".codex-dev.user@example.com"} {
		writeLeakCheckCodexHome(t, filepath.Join(home, name), now)
	}
	service := app.NewQuotaPollingService(t.TempDir())
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	service.Start(ctx)
	t.Cleanup(service.Stop)
	var qs []usage.Quota
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		qs = service.Quotas()
		codex := 0
		for _, q := range qs {
			if q.Provider == "codex" && q.Known {
				codex++
			}
		}
		if codex == 3 {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	in := v2MarshalIn{Now: now, QuotaAccounts: qs, Quotas: map[string]usage.Quota{}}
	for _, q := range usage.DispatchQuotas(qs) {
		in.Quotas[q.Provider] = q
	}
	data, err := json.Marshal(webboard.FromBoard(vm.Board{Limits: buildV2Limits(in)}))
	if err != nil {
		t.Fatal(err)
	}
	frame := string(data)
	if !strings.Contains(frame, `"label":"~/.codex-2"`) || !strings.Contains(frame, `"plan":"Team"`) ||
		!strings.Contains(frame, `"label":"~/.codex-…"`) || !strings.Contains(frame, `"account":"~/.codex-…"`) {
		t.Fatalf("frame lacks the account identity: %s", frame)
	}
	real, _ := filepath.EvalSymlinks(home)
	for _, leak := range []string{"tok-LEAKCHECK", "@example.com", "eyJ", home, real} {
		if strings.Contains(frame, leak) {
			t.Fatalf("frame holds %q: %s", leak, frame)
		}
	}
}

func writeLeakCheckCodexHome(t *testing.T, dir string, now time.Time) {
	t.Helper()
	claims, _ := json.Marshal(map[string]any{"email": "developer@example.com", "https://api.openai.com/auth": map[string]any{"chatgpt_plan_type": "team"}})
	auth, _ := json.Marshal(map[string]any{"auth_mode": "chatgpt", "OPENAI_API_KEY": nil, "last_refresh": now.Add(-time.Hour).UTC().Format(time.RFC3339),
		"tokens": map[string]any{"access_token": "tok-LEAKCHECK-a", "refresh_token": "tok-LEAKCHECK-r",
			"id_token": "eyJhbGciOiJub25lIn0." + base64.RawURLEncoding.EncodeToString(claims) + ".sig"}})
	at := now.Add(-time.Minute).UTC()
	day := filepath.Join(dir, "sessions", at.Format("2006"), at.Format("01"), at.Format("02"))
	if err := os.MkdirAll(day, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "auth.json"), auth, 0o600); err != nil {
		t.Fatal(err)
	}
	line := fmt.Sprintf(`{"timestamp":%q,"type":"event_msg","payload":{"type":"token_count","rate_limits":{"limit_id":"codex","primary":{"used_percent":30,"window_minutes":300,"resets_at":%d}}}}`+"\n",
		at.Format(time.RFC3339), now.Add(time.Hour).Unix())
	if err := os.WriteFile(filepath.Join(day, "rollout-a.jsonl"), []byte(line), 0o600); err != nil {
		t.Fatal(err)
	}
}

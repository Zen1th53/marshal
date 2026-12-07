package app

import (
	"encoding/base64"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/Zen1th53/marshal/internal/usage"
)

// writeFakeCodexHome makes a signed-in Codex home under dir whose newest
// session log leaves left percent, with a fake id_token naming email, plan
// and a user id made from the email, and placeholder tokens a leak check
// can find.
func writeFakeCodexHome(t *testing.T, dir, email, plan string, left float64, now time.Time) {
	t.Helper()
	claims, _ := json.Marshal(map[string]any{"email": email, "https://api.openai.com/auth": map[string]any{
		"chatgpt_plan_type": plan, "chatgpt_user_id": "user-" + email, "chatgpt_account_id": "ws-" + email}})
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
	line := fmt.Sprintf(`{"timestamp":%q,"type":"event_msg","payload":{"type":"token_count","rate_limits":{"limit_id":"codex","primary":{"used_percent":%g,"window_minutes":300,"resets_at":%d}}}}`+"\n",
		at.Format(time.RFC3339), 100-left, now.Add(time.Hour).Unix())
	if err := os.WriteFile(filepath.Join(day, "rollout-"+at.Format("2006-01-02T15-04-05")+"-s.jsonl"), []byte(line), 0o600); err != nil {
		t.Fatal(err)
	}
}

// isolateCodexHomes points HOME, CODEX_HOME and the user cache at temp
// dirs, so no test lists or reads a real Codex home.
func isolateCodexHomes(t *testing.T) string {
	t.Helper()
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("CODEX_HOME", "")
	t.Setenv("XDG_CACHE_HOME", t.TempDir())
	t.Setenv("MARSHAL_NO_USAGE_PROBES", "1")
	return home
}

func TestProviderQuotaJobsOneJobPerCodexHome(t *testing.T) {
	home := isolateCodexHomes(t)
	now := time.Now()
	writeFakeCodexHome(t, filepath.Join(home, ".codex"), "developer@example.com", "team", 80, now)
	writeFakeCodexHome(t, filepath.Join(home, ".codex-2"), "dev@example.com", "plus", 50, now)
	writeFakeCodexHome(t, filepath.Join(home, ".codex-work"), "fixture@example.invalid", "pro", 20, now)
	var codex []QuotaJob
	for _, job := range providerQuotaJobsIn(t.TempDir(), home) {
		if job.Provider == "codex" {
			codex = append(codex, job)
		}
	}
	want := []struct {
		account, label, plan, email string
		left                        float64
	}{
		{"", "~/.codex", "Team", "dev…@example.com", 80},
		{"~/.codex-2", "~/.codex-2", "Plus", "d…@example.com", 50},
		{"~/.codex-work", "~/.codex-work", "Pro", "fix…@example.invalid", 20},
	}
	if len(codex) != len(want) {
		t.Fatalf("codex jobs = %d, want %d", len(codex), len(want))
	}
	for i, w := range want {
		job := codex[i]
		if job.Account != w.account || job.Refresh == nil {
			t.Fatalf("job %d = account %q, refresh %v", i, job.Account, job.Refresh != nil)
		}
		q := job.Read(t.Context(), now)
		win, ok := q.Binding()
		if !ok || win.LeftPercent != w.left || q.Label != w.label || q.Plan != w.plan || q.Email != w.email {
			t.Fatalf("job %d read %+v", i, q)
		}
	}
}

func TestPublishQuotaKeepsAccountIdentity(t *testing.T) {
	now := time.Date(2026, 12, 1, 10, 0, 0, 0, time.UTC)
	job := QuotaJob{Provider: "codex", Account: "~/.codex-2", Label: "~/.codex-2"}
	service := NewPollingServiceWithOptions(PollingOptions{QuotaJobs: []QuotaJob{job}})
	service.publishQuota(0, job, usage.Quota{Known: true, AsOf: now, Label: "~/.codex-2", Plan: "Team", PlanAsOf: now, Email: "d…@example.com",
		Windows: []usage.Window{{Label: "5h", LeftPercent: 40, ResetsAt: now.Add(time.Hour)}}}, now)
	q := service.Quotas()[0]
	if q.Account != "~/.codex-2" || q.Label != "~/.codex-2" || q.Plan != "Team" || !q.PlanAsOf.Equal(now) || q.Email != "d…@example.com" {
		t.Fatalf("published %+v", q)
	}
	// A timeout names no account: the job's label stays.
	fresh := NewPollingServiceWithOptions(PollingOptions{QuotaJobs: []QuotaJob{job}})
	fresh.publishQuota(0, job, usage.Quota{Err: "The provider limit read timed out."}, now)
	if q := fresh.Quotas()[0]; q.Label != "~/.codex-2" || q.Account != "~/.codex-2" {
		t.Fatalf("timeout published %+v", q)
	}
}

func TestDispatchOnlyProjections(t *testing.T) {
	now := time.Date(2026, 12, 1, 10, 0, 0, 0, time.UTC)
	qs := []usage.Quota{
		{Provider: "codex", Account: "~/.codex-2", Label: "~/.codex-2", Known: true, AsOf: now,
			Windows: []usage.Window{{Label: "5h", LeftPercent: 0, ResetsAt: now.Add(time.Hour)}}},
		{Provider: "codex", Known: true, AsOf: now,
			Windows: []usage.Window{{Label: "5h", LeftPercent: 80, ResetsAt: now.Add(time.Hour)}}},
		{Provider: "claude", Account: "", Known: true, AsOf: now,
			Windows: []usage.Window{{Label: "5h", LeftPercent: 10, ResetsAt: now.Add(time.Hour)}}},
	}
	text, low := PlanQuotaText(qs, []string{"codex"}, 2, now)
	if low || !strings.Contains(text, "codex 80%") {
		t.Fatalf("plan text = %q, low %v", text, low)
	}
	if got := waitingText(qs, "claude", 1, now); !strings.Contains(got, "codex can take it (80% left)") {
		t.Fatalf("waiting text = %q", got)
	}
	notes := LowQuotaNotes(qs, map[string]int{"codex": 3}, map[string]LimitWarned{}, now)
	for _, n := range notes {
		if strings.HasPrefix(n, "codex") {
			t.Fatalf("an extra home's spent limit warned: %q", n)
		}
	}
}

// A copy of the active home (same account, same refresh token) is not a
// job, so Refresh limits never starts codex app-server in it.
func TestProviderQuotaJobsSkipCopiedCodexHome(t *testing.T) {
	home := isolateCodexHomes(t)
	now := time.Now()
	writeFakeCodexHome(t, filepath.Join(home, ".codex"), "developer@example.com", "team", 80, now)
	writeFakeCodexHome(t, filepath.Join(home, ".codex-backup"), "developer@example.com", "team", 10, now)
	writeFakeCodexHome(t, filepath.Join(home, ".codex-2"), "dev@example.com", "plus", 50, now)
	// A sign-in whose id_token names no user cannot be told apart from a
	// copy: it is shown, but never refreshed.
	noid := filepath.Join(home, ".codex-noid")
	writeFakeCodexHome(t, noid, "dev@example.com", "plus", 50, now)
	claims, _ := json.Marshal(map[string]any{"email": "dev@example.com"})
	auth, _ := json.Marshal(map[string]any{"auth_mode": "chatgpt", "tokens": map[string]any{
		"refresh_token": "tok-LEAKCHECK-r", "id_token": "eyJhbGciOiJub25lIn0." + base64.RawURLEncoding.EncodeToString(claims) + ".sig"}})
	if err := os.WriteFile(filepath.Join(noid, "auth.json"), auth, 0o600); err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, job := range providerQuotaJobsIn(t.TempDir(), home) {
		if job.Provider == "codex" {
			got = append(got, fmt.Sprintf("%s refresh=%v", job.Label, job.Refresh != nil))
		}
	}
	if want := "~/.codex refresh=true|~/.codex-2 refresh=true|~/.codex-noid refresh=false"; strings.Join(got, "|") != want {
		t.Fatalf("codex jobs = %q, want %q", got, want)
	}
}

// A home named after its account shows that email half-masked in the job's
// label and account key and in every read, never whole.
func TestProviderQuotaJobsMaskEmailHomeName(t *testing.T) {
	home := isolateCodexHomes(t)
	now := time.Now()
	writeFakeCodexHome(t, filepath.Join(home, ".codex"), "developer@example.com", "team", 80, now)
	writeFakeCodexHome(t, filepath.Join(home, ".codex-dev.user@example.com"), "dev.user@example.com", "plus", 50, now)
	var extra *QuotaJob
	jobs := providerQuotaJobsIn(t.TempDir(), home)
	for i := range jobs {
		if jobs[i].Provider == "codex" && jobs[i].Account != "" {
			extra = &jobs[i]
		}
	}
	if extra == nil {
		t.Fatal("the email-named home is not listed")
	}
	q := extra.Read(t.Context(), now)
	text := fmt.Sprintf("%+v %+v", *extra, q)
	if strings.Contains(text, "dev.user@") || extra.Label != "~/.codex-dev…@example.com" || extra.Account != extra.Label || q.Label != extra.Label {
		t.Fatalf("job %+v read %+v", *extra, q)
	}
}

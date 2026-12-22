package usage

import (
	"context"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/Zen1th53/marshal/internal/testutil/processcheck"
	"github.com/Zen1th53/marshal/internal/workerlaunch"
)

func fakeCodexAppServer(t *testing.T, body string) {
	t.Helper()
	bin := t.TempDir()
	t.Setenv("PATH", bin)
	t.Setenv("HOME", t.TempDir())
	t.Setenv("MARSHAL_NO_USAGE_PROBES", "")
	script := `#!/bin/sh
set -eu
[ "$#" = 1 ] && [ "$1" = app-server ] || exit 10
IFS= read -r request
case "$request" in
  *'"id":1,"method":"initialize"'*'"clientInfo"'*) ;;
  *) exit 11 ;;
esac
printf '%s\n' '{"id":1,"result":{}}'
IFS= read -r request
[ "$request" = '{"method":"initialized"}' ] || exit 12
IFS= read -r request
case "$request" in
  *'"id":2,"method":"account/rateLimits/read"'*'"excludeResetCreditDetails":true'*) ;;
  *) exit 13 ;;
esac
` + body
	if err := os.WriteFile(filepath.Join(bin, "codex"), []byte(script), 0o700); err != nil {
		t.Fatal(err)
	}
}

func TestCodexAppServerBucketsAndShutdown(t *testing.T) {
	home := t.TempDir()
	server := processcheck.NewLifetimePipe(t, "Codex app-server")
	t.Setenv("CODEX_HOME", t.TempDir())
	t.Setenv("EXPECTED_CODEX_HOME", home)
	t.Setenv("SERVER_LIFETIME_PIPE", server.Path)
	short, long := now.Add(time.Hour), now.Add(7*24*time.Hour)
	fakeCodexAppServer(t, fmt.Sprintf(`
[ "$CODEX_HOME" = "$EXPECTED_CODEX_HOME" ] || exit 14
exec 3>"$SERVER_LIFETIME_PIPE"
printf x >&3
printf '%%s\n' '{"method":"account/rateLimits/updated","params":{"rateLimits":{}}}'
printf '%%s\n' '{"id":2,"method":"server/request","params":{}}'
printf '%%s\n' '{"id":2,"result":{"accountId":"provider-account-id","rateLimits":{"limitId":"codex","primary":{"usedPercent":20,"windowDurationMins":300,"resetsAt":%d},"secondary":{"usedPercent":30,"windowDurationMins":10080,"resetsAt":%d}},"rateLimitsByLimitId":{"special":{"limitName":"Special model","primary":{"usedPercent":99.1,"windowDurationMins":60,"resetsAt":%d}},"codex":{"primary":{"usedPercent":25,"windowDurationMins":300,"resetsAt":%d}}}}}'
exec /bin/sleep 30
`, short.Unix(), long.Unix(), short.Unix(), short.Unix()))
	result, err := fetchCodexRateLimits(context.Background(), home)
	if err != nil {
		t.Fatal(err)
	}
	wins, known, reason := result.windows(now)
	q := Quota{Provider: "codex", Known: known, Windows: wins, Reason: reason}
	if !q.Known || q.Reason != "" {
		t.Fatalf("app-server quota = %+v", q)
	}
	want := []Window{
		{Label: "5h", LeftPercent: 75, Duration: 5 * time.Hour, ResetsAt: short},
		{Label: "wk", LeftPercent: 70, Duration: 7 * 24 * time.Hour, ResetsAt: long},
		{Label: "Other Codex limit · 1h", LeftPercent: 0.9, Duration: time.Hour, ResetsAt: short},
	}
	if len(q.Windows) != len(want) {
		t.Fatalf("buckets = %+v, want %+v", q.Windows, want)
	}
	for i, got := range q.Windows {
		expected := want[i]
		if got.Label != expected.Label || math.Abs(got.LeftPercent-expected.LeftPercent) > 1e-9 ||
			got.Duration != expected.Duration || !got.ResetsAt.Equal(expected.ResetsAt) {
			t.Errorf("window %d = %+v, want %+v", i, got, expected)
		}
	}
	if win, ok := q.ModelBinding("gpt-5.5-codex"); !ok || win.LeftPercent != 70 || win.LimitID != "" {
		t.Fatalf("gpt-5.5-codex binds %+v %v, want the main bucket's weekly 70%%, not the Special model bucket", win, ok)
	}
	server.WaitStarted(t, 0)
	var shutdownWait time.Duration
	if workerlaunch.OSConfinement && runtime.GOOS == "linux" {
		// Wait reaps bubblewrap. The namespace processes can still be exiting.
		shutdownWait = time.Second
	}
	server.WaitExited(t, shutdownWait)
}

func TestCodexAppServerAcceptsLegacyView(t *testing.T) {
	home := t.TempDir()
	t.Setenv("CODEX_HOME", home)
	t.Setenv("EXPECTED_CODEX_HOME", home)
	fakeCodexAppServer(t, fmt.Sprintf(`
[ "$CODEX_HOME" = "$EXPECTED_CODEX_HOME" ] || exit 14
printf '%%s\n' '{"id":2,"result":{"rateLimits":{"primary":{"usedPercent":10,"resetsAt":%d},"secondary":{"usedPercent":90,"windowDurationMins":10080,"resetsAt":%d}},"rateLimitsByLimitId":null}}'
`, now.Add(time.Hour).Unix(), now.Unix()))
	result, err := fetchCodexRateLimits(context.Background(), home)
	if err != nil {
		t.Fatal(err)
	}
	wins, known, _ := result.windows(now)
	if !known || len(wins) != 2 || wins[0].Label != "primary" ||
		wins[0].LeftPercent != 90 || wins[0].Duration != 0 || !resetWindow(wins[1], now) {
		t.Fatalf("legacy-only windows = %+v", wins)
	}
}

func TestCodexAppServerErrorIsAFailedRead(t *testing.T) {
	fakeCodexAppServer(t, `printf '%s\n' '{"id":2,"error":{"code":5,"message":"private diagnostic"}}'`+"\n")
	if _, err := fetchCodexRateLimits(context.Background(), t.TempDir()); err == nil ||
		err.Error() != "Codex app-server quota request failed" {
		t.Fatalf("error reply = %v", err)
	}
}

func TestCodexAppServerDeadlineWithInheritedPipe(t *testing.T) {
	fakeCodexAppServer(t, "/bin/sleep 30 &\nwait\n")
	ctx, cancel := context.WithTimeout(context.Background(), 200*time.Millisecond)
	defer cancel()
	start := time.Now()
	_, err := fetchCodexRateLimits(ctx, t.TempDir())
	if elapsed := time.Since(start); elapsed >= 3*time.Second {
		t.Fatalf("server exceeded deadline by %s", elapsed-200*time.Millisecond)
	}
	if err == nil || err.Error() != "Codex app-server quota read timed out" {
		t.Fatalf("timed-out read = %v", err)
	}
}

// A per-model Codex bucket limits only its own model; every other model and
// the provider as a whole are limited by the main "codex" bucket.
func TestCodexModelBucketsBindOnlyTheirModel(t *testing.T) {
	used := func(p float64) *float64 { return &p }
	reset := now.Add(time.Hour).Unix()
	r := codexRateLimitsResponse{ByLimitID: map[string]codexRateLimitSnapshot{
		"codex": {LimitID: "codex", Primary: &codexAppRateWindow{UsedPercent: used(20), Minutes: 300, ResetsAt: reset},
			Secondary: &codexAppRateWindow{UsedPercent: used(10), Minutes: 10080, ResetsAt: reset + 3600}},
		"codex_bengalfox": {LimitID: "codex_bengalfox", LimitName: "GPT-5.3-Codex-Spark", NormalModelSlug: "gpt-5.3-codex-spark",
			Primary: &codexAppRateWindow{UsedPercent: used(100), Minutes: 300, ResetsAt: reset}},
		"metered": {LimitID: "metered", LimitName: "Metered feature",
			Primary: &codexAppRateWindow{UsedPercent: used(100), Minutes: 300, ResetsAt: reset}},
	}}
	wins, known, _ := r.windows(now)
	q := Quota{Provider: "codex", Known: known, Windows: wins}
	if win, ok := q.Binding(); !ok || win.LeftPercent != 80 || win.LimitID != "" {
		t.Fatalf("provider binding = %+v %v, want the main bucket's 80%%", win, ok)
	}
	for _, model := range []string{"gpt-5.5", "gpt-5.3-codex", "openai/gpt-5.3-codex-spark-x"} {
		if win, ok := q.ModelBinding(model); !ok || win.LeftPercent != 80 {
			t.Errorf("%s binds %+v %v, want the main bucket's 80%%", model, win, ok)
		}
	}
	for _, model := range []string{"gpt-5.3-codex-spark", "openai/GPT-5.3-Codex-Spark"} {
		if win, ok := q.ModelBinding(model); !ok || win.LeftPercent != 0 || win.LimitModel != "gpt-5.3-codex-spark" {
			t.Errorf("%s binds %+v %v, want its own spent bucket", model, win, ok)
		}
	}
}

// The answer recorded from codex-cli 0.177.4 (account and balance masked)
// goes through the CLI read, the shared cache and the reader every surface
// uses, and costs the one request the limits already cost.
func TestCodexRecordedAnswerCarriesResetCredits(t *testing.T) {
	requests := filepath.Join(t.TempDir(), "requests")
	t.Setenv("REQUESTS", requests)
	t.Setenv("ANSWER", strings.TrimSpace(string(fixture(t, "codex-ratelimits-read.json"))))
	fakeCodexLimits(t, fetchCodexRateLimits)
	fakeCodexAppServer(t, `printf '%s\n' "$request" >> "$REQUESTS"
printf '%s\n' "$ANSWER"
while IFS= read -r request; do printf '%s\n' "$request" >> "$REQUESTS"; done
`)
	home := t.TempDir()
	at := time.Unix(1797916585, 0).Add(-time.Hour)
	if _, err := RefreshCodexLimits(t.Context(), home, at); err != nil {
		t.Fatal(err)
	}
	q := ReadCodexLimits(at, home)
	if win, ok := q.Binding(); !ok || win.LeftPercent != 45 || q.Plan != "Team" {
		t.Fatalf("recorded limits = %+v", q)
	}
	if q.ResetCredits == nil || *q.ResetCredits != 0 {
		t.Errorf("reset credits = %v, want the reported 0", show(q.ResetCredits))
	}
	if q.UsageAllowed == nil || !*q.UsageAllowed {
		t.Errorf("usage allowed = %v, want the reported true", show(q.UsageAllowed))
	}
	sent, err := os.ReadFile(requests)
	if err != nil || strings.Count(string(sent), "\n") != 1 {
		t.Errorf("requests after initialize = %q, %v, want one", sent, err)
	}
}

func show[T any](v *T) string {
	if v == nil {
		return "unknown"
	}
	return fmt.Sprint(*v)
}

func TestCodexResetCreditsAndUsageAllowed(t *testing.T) {
	for _, c := range []struct{ name, fields, credits, allowed string }{
		{"absent", ``, "unknown", "unknown"},
		{"null", `,"rateLimitResetCredits":null,"ordinaryUsageAllowed":null`, "unknown", "unknown"},
		{"no count", `,"rateLimitResetCredits":{"credits":null}`, "unknown", "unknown"},
		{"null count", `,"rateLimitResetCredits":{"availableCount":null}`, "unknown", "unknown"},
		{"none left", `,"rateLimitResetCredits":{"availableCount":0},"ordinaryUsageAllowed":false`, "0", "false"},
		{"two", `,"rateLimitResetCredits":{"availableCount":2},"ordinaryUsageAllowed":true`, "2", "true"},
		{"negative", `,"rateLimitResetCredits":{"availableCount":-1}`, "unknown", "unknown"},
		{"another shape", `,"rateLimitResetCredits":[2],"ordinaryUsageAllowed":"yes"`, "unknown", "unknown"},
	} {
		t.Run(c.name, func(t *testing.T) {
			fakeCodexLimits(t, fetchCodexRateLimits)
			t.Setenv("ANSWER", fmt.Sprintf(`{"id":2,"result":{"rateLimits":{"primary":{"usedPercent":10,"windowDurationMins":300,"resetsAt":%d}}%s}}`,
				now.Add(time.Hour).Unix(), c.fields))
			fakeCodexAppServer(t, `printf '%s\n' "$ANSWER"`+"\n")
			home := t.TempDir()
			if _, err := RefreshCodexLimits(t.Context(), home, now); err != nil {
				t.Fatal(err)
			}
			q := ReadCodexLimits(now, home)
			if win, ok := q.Binding(); !ok || win.LeftPercent != 90 {
				t.Fatalf("windows lost: %+v", q)
			}
			if got := show(q.ResetCredits); got != c.credits {
				t.Errorf("reset credits = %s, want %s", got, c.credits)
			}
			if got := show(q.UsageAllowed); got != c.allowed {
				t.Errorf("usage allowed = %s, want %s", got, c.allowed)
			}
		})
	}
}

// The two values are as old as the app-server answer that gave them, however
// new the session log is, and an answer without them clears them.
func TestCodexResetCreditsAreDatedByTheirAnswer(t *testing.T) {
	reset := now.Add(3 * time.Hour)
	answer := codexResponse(20, reset)
	answer.ResetCredits, answer.UsageAllowed = []byte(`{"availableCount":2}`), []byte(`false`)
	fail := false
	fakeCodexLimits(t, func(context.Context, string) (codexRateLimitsResponse, error) {
		if fail {
			return codexRateLimitsResponse{}, fmt.Errorf("Codex app-server quota request failed")
		}
		return answer, nil
	})
	home := t.TempDir()
	want := func(at time.Time, credits, allowed string) Quota {
		t.Helper()
		q := ReadCodexLimits(at, home)
		if show(q.ResetCredits) != credits || show(q.UsageAllowed) != allowed {
			t.Errorf("after %s: %s, %s; want %s, %s", at.Sub(now), show(q.ResetCredits), show(q.UsageAllowed), credits, allowed)
		}
		return q
	}
	refresh := func(at time.Time) { _, _ = RefreshCodexLimits(t.Context(), home, at) }
	refresh(now)
	want(now.Add(FreshFor-time.Second), "2", "false")

	fail = true
	failed := now.Add(CodexAppServerEvery)
	refresh(failed)
	if q := want(failed, "2", "false"); q.Err == "" || !q.Stale {
		t.Errorf("failed read not marked: %+v", q)
	}

	late := now.Add(FreshFor)
	place(t, filepath.Join(home, "sessions"), late.UTC().Format("2006/01/02"), "rollout-a.jsonl",
		fmt.Appendf(nil, "{\"timestamp\":%q,\"rate_limits\":{\"primary\":{\"used_percent\":30,\"window_minutes\":300,\"resets_at\":%d}}}\n",
			late.UTC().Format(time.RFC3339Nano), reset.Unix()), late)
	if q := want(late, "unknown", "unknown"); !q.Known || q.Stale {
		t.Errorf("the session log is not current: %+v", q)
	}

	fail = false
	refresh(late)
	want(late, "2", "false")
	answer.ResetCredits, answer.UsageAllowed = nil, nil
	refresh(late.Add(CodexAppServerEvery))
	want(late.Add(CodexAppServerEvery), "unknown", "unknown")
}

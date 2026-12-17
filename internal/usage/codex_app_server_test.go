package usage

import (
	"context"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"runtime"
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

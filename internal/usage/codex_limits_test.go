package usage

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"syscall"
	"testing"
	"time"
)

// fakeCodexLimits points the cache at a temporary folder and replaces the
// app-server read, so no test starts codex or writes the user's cache.
func fakeCodexLimits(t *testing.T, fetch func(context.Context, string) (codexRateLimitsResponse, error)) {
	t.Helper()
	dir := t.TempDir()
	oldDir, oldFetch := codexLimitsDir, codexFetch
	codexLimitsDir = func() (string, error) { return filepath.Join(dir, "codex-limits"), nil }
	codexFetch = fetch
	t.Setenv("MARSHAL_NO_USAGE_PROBES", "")
	t.Cleanup(func() { codexLimitsDir, codexFetch = oldDir, oldFetch })
}

func codexResponse(used float64, reset time.Time) codexRateLimitsResponse {
	return codexRateLimitsResponse{RateLimits: &codexRateLimitSnapshot{LimitID: "codex",
		Primary: &codexAppRateWindow{UsedPercent: &used, Minutes: 300, ResetsAt: reset.Unix()}}}
}

// The app-server runs only on an explicit refresh, at most every
// CodexAppServerEvery per home counting failed attempts, and its figures
// reach every reader of that home through the shared cache.
func TestCodexRefreshIsThrottledPerHomeAndShared(t *testing.T) {
	var calls atomic.Int64
	fail := false
	fakeCodexLimits(t, func(context.Context, string) (codexRateLimitsResponse, error) {
		calls.Add(1)
		if fail {
			return codexRateLimitsResponse{}, errors.New("Codex app-server quota request failed")
		}
		return codexResponse(35, now.Add(time.Hour)), nil
	})
	home := t.TempDir()
	if q := ReadCodexLimits(now, home); q.Known || q.Reason != ReasonNoFile || q.Err != "" {
		t.Fatalf("before any read = %+v", q)
	}
	if calls.Load() != 0 {
		t.Fatal("the scheduled read started the app-server")
	}
	if _, err := RefreshCodexLimits(context.Background(), home, now); err != nil || calls.Load() != 1 {
		t.Fatalf("refresh = %v, calls %d", err, calls.Load())
	}
	q := ReadCodexLimits(now.Add(time.Second), home)
	if win, ok := q.Binding(); !ok || win.LeftPercent != 65 || q.Source() != "codex app-server" || !q.AsOf.Equal(now) || q.Account != "" || q.Label != "" {
		t.Fatalf("after refresh = %+v", q)
	}
	_, _ = RefreshCodexLimits(context.Background(), home, now.Add(CodexAppServerEvery-time.Second))
	if calls.Load() != 1 {
		t.Fatalf("a second refresh within %s started the app-server again", CodexAppServerEvery)
	}
	fail = true
	if _, err := RefreshCodexLimits(context.Background(), home, now.Add(CodexAppServerEvery)); err == nil || calls.Load() != 2 {
		t.Fatalf("failed refresh = %v, calls %d", err, calls.Load())
	}
	if q := ReadCodexLimits(now.Add(CodexAppServerEvery), home); !q.Known || !q.AsOf.Equal(now) || !q.Stale || q.Err == "" {
		t.Fatalf("a failed refresh dropped the cached figures: %+v", q)
	}
	_, _ = RefreshCodexLimits(context.Background(), home, now.Add(CodexAppServerEvery+time.Minute))
	if calls.Load() != 2 {
		t.Fatal("a failed attempt was retried before the interval passed")
	}
	t.Setenv("MARSHAL_NO_USAGE_PROBES", "1")
	_, _ = RefreshCodexLimits(context.Background(), home, now.Add(time.Hour))
	if calls.Load() != 2 {
		t.Fatal("MARSHAL_NO_USAGE_PROBES did not turn the app-server read off")
	}
	t.Setenv("MARSHAL_NO_USAGE_PROBES", "")
	fail = false
	later := now.Add(2 * CodexAppServerEvery)
	if changed, err := RefreshCodexLimits(t.Context(), home, later); !changed || err != nil || calls.Load() != 3 {
		t.Fatalf("recovery refresh: changed %v, error %v, calls %d", changed, err, calls.Load())
	}
	if q := ReadCodexLimits(later, home); !q.Known || q.Stale || q.Err != "" {
		t.Fatalf("successful refresh left a stale figure or error: %+v", q)
	}
}

// Never two reads of one home at once, in this process or another.
func TestCodexRefreshNeverOverlapsForOneHome(t *testing.T) {
	started, release := make(chan struct{}), make(chan struct{})
	var calls atomic.Int64
	fakeCodexLimits(t, func(context.Context, string) (codexRateLimitsResponse, error) {
		calls.Add(1)
		close(started)
		<-release
		return codexResponse(10, now.Add(time.Hour)), nil
	})
	home := t.TempDir()
	done := make(chan error, 1)
	go func() { _, err := RefreshCodexLimits(context.Background(), home, now); done <- err }()
	<-started
	if _, err := RefreshCodexLimits(context.Background(), home, now.Add(time.Hour)); !errors.Is(err, ErrCodexLimitsBusy) {
		t.Fatalf("second refresh while one runs = %v, want busy", err)
	}
	close(release)
	if err := <-done; err != nil {
		t.Fatal(err)
	}
	// Another process holding the lock counts the same.
	resolved, _ := codexHomeDir(home)
	path, _ := codexLimitsFile(resolved)
	lock, err := os.OpenFile(path+".lock", os.O_RDWR, 0)
	if err != nil {
		t.Fatal(err)
	}
	defer lock.Close()
	if err := syscall.Flock(int(lock.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
		t.Fatal(err)
	}
	if _, err := RefreshCodexLimits(context.Background(), home, now.Add(time.Hour)); !errors.Is(err, ErrCodexLimitsBusy) {
		t.Fatalf("refresh while another process reads = %v, want busy", err)
	}
	if calls.Load() != 1 {
		t.Fatalf("app-server reads = %d, want 1", calls.Load())
	}
	if info, err := os.Stat(filepath.Dir(path)); err != nil || info.Mode().Perm() != 0o700 {
		t.Fatalf("cache folder %v %v, want 0700", info, err)
	}
}

// The session log and the cached app-server read: the newer one is shown, and
// a reset applies only to its own window.
func TestCodexLimitsShowTheNewerSource(t *testing.T) {
	fakeCodexLimits(t, func(context.Context, string) (codexRateLimitsResponse, error) {
		return codexResponse(90, now.Add(time.Hour)), nil
	})
	home := t.TempDir()
	place(t, filepath.Join(home, "sessions"), "2026/11/08", "rollout-a.jsonl", fixture(t, "model.jsonl"), now)
	logged := ReadCodexLimits(now, home)
	if !logged.Known || logged.Source() != "codex session log" || logged.Model != "gpt-6.1-sol" {
		t.Fatalf("session log = %+v", logged)
	}
	if _, err := RefreshCodexLimits(context.Background(), home, now); err != nil {
		t.Fatal(err)
	}
	q := ReadCodexLimits(now, home)
	if q.Source() != "codex app-server" || !q.AsOf.Equal(now) || q.Model != "gpt-6.1-sol" {
		t.Fatalf("newer app-server read not shown: %+v", q)
	}
	if q := ReadCodexLimits(now.Add(2*time.Hour), home); !q.Known || len(q.Windows) != 2 || !resetWindow(q.Windows[0], now.Add(time.Hour)) || q.Windows[1].LeftPercent != 49 {
		t.Fatalf("cached short reset lost the weekly reading: %+v", q)
	}
}

func TestCodexLimitsChooseNewestReportPerBucket(t *testing.T) {
	fakeCodexLimits(t, func(context.Context, string) (codexRateLimitsResponse, error) {
		result := codexResponse(90, now.Add(time.Hour))
		used := 100.0
		result.ByLimitID = map[string]codexRateLimitSnapshot{
			"codex_bengalfox": {NormalModelSlug: "gpt-5.3-codex-spark", Primary: &codexAppRateWindow{
				UsedPercent: &used, Minutes: 300, ResetsAt: now.Add(time.Hour).Unix(),
			}},
		}
		return result, nil
	})
	home := t.TempDir()
	if _, err := RefreshCodexLimits(t.Context(), home, now); err != nil {
		t.Fatal(err)
	}
	for _, reset := range []bool{false, true} {
		at := now.Add(time.Minute)
		resets := now.Add(time.Hour)
		if reset {
			resets = now
		}
		log := fmt.Sprintf("{\"timestamp\":%q,\"rate_limits\":{\"primary\":{\"used_percent\":20,\"window_minutes\":300,\"resets_at\":%d}}}\n", at.Format(time.RFC3339Nano), resets.Unix())
		place(t, filepath.Join(home, "sessions"), "2026/11/08", "rollout-a.jsonl", []byte(log), at)
		q := ReadCodexLimits(at, home)
		want := 80.0
		if reset {
			want = 10 // Keep the active app-server window over a reset log window.
		}
		if win, ok := q.Binding(); !ok || win.LeftPercent != want || !win.ResetsAt.Equal(now.Add(time.Hour)) {
			t.Errorf("reset=%v: main binding = %+v, %v", reset, win, ok)
		}
		if win, ok := q.ModelBinding("gpt-5.3-codex-spark"); !ok || win.LeftPercent != 0 {
			t.Errorf("reset=%v: Spark binding = %+v, %v", reset, win, ok)
		}
	}
}

func TestCodexRefreshSharesSymlinkAlias(t *testing.T) {
	calls := 0
	fakeCodexLimits(t, func(context.Context, string) (codexRateLimitsResponse, error) {
		calls++
		return codexResponse(20, now.Add(time.Hour)), nil
	})
	home := t.TempDir()
	alias := filepath.Join(t.TempDir(), "alias")
	if err := os.Symlink(home, alias); err != nil {
		t.Fatal(err)
	}
	if _, err := RefreshCodexLimits(t.Context(), home, now); err != nil {
		t.Fatal(err)
	}
	if q := ReadCodexLimits(now, alias); !q.Known {
		t.Errorf("alias cannot read the shared cache: %+v", q)
	}
	if _, err := RefreshCodexLimits(t.Context(), alias, now.Add(time.Second)); err != nil {
		t.Fatal(err)
	}
	if calls != 1 {
		t.Fatalf("app-server started %d times for the same home", calls)
	}
}

func TestCodexCacheDoesNotWaitForFIFO(t *testing.T) {
	for _, linked := range []bool{false, true} {
		t.Run(fmt.Sprint(linked), func(t *testing.T) {
			fakeCodexLimits(t, func(context.Context, string) (codexRateLimitsResponse, error) {
				return codexResponse(20, now.Add(time.Hour)), nil
			})
			home := t.TempDir()
			resolved, _ := codexHomeDir(home)
			path, err := codexLimitsFile(resolved)
			if err != nil {
				t.Fatal(err)
			}
			if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
				t.Fatal(err)
			}
			fifo := path
			if linked {
				fifo = filepath.Join(t.TempDir(), "fixture.fifo")
				if err := os.Symlink(fifo, path); err != nil {
					t.Fatal(err)
				}
			}
			if err := syscall.Mkfifo(fifo, 0o600); err != nil {
				t.Fatal(err)
			}
			done := make(chan error, 1)
			go func() { _, err := RefreshCodexLimits(t.Context(), home, now); done <- err }()
			select {
			case err := <-done:
				if err != nil {
					t.Fatal(err)
				}
			case <-time.After(300 * time.Millisecond):
				fd, err := syscall.Open(fifo, syscall.O_WRONLY|syscall.O_NONBLOCK, 0)
				if err != nil {
					t.Fatal(err)
				}
				_ = syscall.Close(fd)
				<-done
				t.Fatal("refresh waited for a writer at the cache path")
			}
			if q := ReadCodexLimits(now, home); !q.Known {
				t.Fatalf("refresh did not replace the unusable cache record: %+v", q)
			}
		})
	}
}

func TestCodexCacheKeepsOnlySafeIdentifiers(t *testing.T) {
	fakeCodexLimits(t, func(context.Context, string) (codexRateLimitsResponse, error) {
		result := codexResponse(20, now.Add(time.Hour))
		result.ByLimitID = map[string]codexRateLimitSnapshot{
			"example@example.test": {LimitName: "example@example.test", NormalModelSlug: "example@example.test", Primary: result.RateLimits.Primary},
		}
		return result, nil
	})
	home := filepath.Join(t.TempDir(), "owner@example.test")
	if err := os.Mkdir(home, 0o700); err != nil {
		t.Fatal(err)
	}
	if _, err := RefreshCodexLimits(t.Context(), home, now); err != nil {
		t.Fatal(err)
	}
	resolved, _ := codexHomeDir(home)
	path, _ := codexLimitsFile(resolved)
	data, err := os.ReadFile(path)
	if err != nil || bytes.Contains(data, []byte("@example.test")) || !bytes.Contains(data, []byte("Other Codex limit")) {
		t.Fatalf("unexpected cache contents = %s, %v", data, err)
	}
	q := ReadCodexLimits(now, home)
	for _, w := range q.Windows {
		if strings.Contains(w.Label, "@") {
			t.Fatalf("private label reported: %+v", w)
		}
	}
}

func TestCodexRefreshCancelsWhileCacheIsBlocked(t *testing.T) {
	fakeCodexLimits(t, func(context.Context, string) (codexRateLimitsResponse, error) {
		t.Error("refresh started the CLI after cancellation")
		return codexRateLimitsResponse{}, nil
	})
	entered, release := make(chan struct{}), make(chan struct{})
	dir := t.TempDir()
	codexLimitsDir = func() (string, error) {
		select {
		case <-entered:
		default:
			close(entered)
		}
		<-release
		return filepath.Join(dir, "codex-limits"), nil
	}
	home := t.TempDir()
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	done := make(chan error, 1)
	go func() { _, err := RefreshCodexLimits(ctx, home, now); done <- err }()
	<-entered
	cancel()
	select {
	case err := <-done:
		close(release)
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("refresh returned %v", err)
		}
	case <-time.After(300 * time.Millisecond):
		close(release)
		<-done
		t.Fatal("refresh could not return while cache I/O was blocked")
	}
}

func TestCodexSessionResetSupersedesCachedModelBucket(t *testing.T) {
	fakeCodexLimits(t, func(context.Context, string) (codexRateLimitsResponse, error) {
		result := codexResponse(20, now.Add(time.Hour))
		result.ByLimitID = map[string]codexRateLimitSnapshot{
			"codex_bengalfox": {Primary: result.RateLimits.Primary},
		}
		return result, nil
	})
	home := t.TempDir()
	if _, err := RefreshCodexLimits(t.Context(), home, now); err != nil {
		t.Fatal(err)
	}
	at := now.Add(time.Minute)
	log := fmt.Sprintf("{\"timestamp\":%q,\"rate_limits\":{\"limit_id\":\"codex_bengalfox\",\"primary\":{\"used_percent\":20,\"window_minutes\":300,\"resets_at\":%d}}}\n", at.Format(time.RFC3339Nano), now.Unix())
	place(t, filepath.Join(home, "sessions"), "2026/11/08", "rollout-a.jsonl", []byte(log), at)
	q := ReadCodexLimits(at, home)
	if win, ok := q.ModelBinding("gpt-5.3-codex-spark"); !ok || win.LeftPercent != 80 || !win.ResetsAt.Equal(now.Add(time.Hour)) {
		t.Errorf("newer Spark reset displaced the active window: %+v", win)
	}
	if win, ok := q.Binding(); !ok || win.LeftPercent != 80 {
		t.Errorf("Spark reset discarded the main bucket: %+v %v", win, ok)
	}
}

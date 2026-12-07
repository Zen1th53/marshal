package usage

import (
	"context"
	"errors"
	"os"
	"path/filepath"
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
	if err := RefreshCodexLimits(context.Background(), home, now); err != nil || calls.Load() != 1 {
		t.Fatalf("refresh = %v, calls %d", err, calls.Load())
	}
	q := ReadCodexLimits(now.Add(time.Second), home)
	if win, ok := q.Binding(); !ok || win.LeftPercent != 65 || q.Source() != "codex app-server" || !q.AsOf.Equal(now) || q.Account != "" || q.Label != "" {
		t.Fatalf("after refresh = %+v", q)
	}
	_ = RefreshCodexLimits(context.Background(), home, now.Add(CodexAppServerEvery-time.Second))
	if calls.Load() != 1 {
		t.Fatalf("a second refresh within %s started the app-server again", CodexAppServerEvery)
	}
	fail = true
	if err := RefreshCodexLimits(context.Background(), home, now.Add(CodexAppServerEvery)); err == nil || calls.Load() != 2 {
		t.Fatalf("failed refresh = %v, calls %d", err, calls.Load())
	}
	if q := ReadCodexLimits(now.Add(CodexAppServerEvery), home); !q.Known || !q.AsOf.Equal(now) {
		t.Fatalf("a failed refresh dropped the cached figures: %+v", q)
	}
	_ = RefreshCodexLimits(context.Background(), home, now.Add(CodexAppServerEvery+time.Minute))
	if calls.Load() != 2 {
		t.Fatal("a failed attempt was retried before the interval passed")
	}
	t.Setenv("MARSHAL_NO_USAGE_PROBES", "1")
	_ = RefreshCodexLimits(context.Background(), home, now.Add(time.Hour))
	if calls.Load() != 2 {
		t.Fatal("MARSHAL_NO_USAGE_PROBES did not turn the app-server read off")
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
	go func() { done <- RefreshCodexLimits(context.Background(), home, now) }()
	<-started
	if err := RefreshCodexLimits(context.Background(), home, now.Add(time.Hour)); !errors.Is(err, ErrCodexLimitsBusy) {
		t.Fatalf("second refresh while one runs = %v, want busy", err)
	}
	close(release)
	if err := <-done; err != nil {
		t.Fatal(err)
	}
	// Another process holding the lock counts the same.
	path, _ := codexLimitsFile(home)
	lock, err := os.OpenFile(path+".lock", os.O_RDWR, 0)
	if err != nil {
		t.Fatal(err)
	}
	defer lock.Close()
	if err := syscall.Flock(int(lock.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
		t.Fatal(err)
	}
	if err := RefreshCodexLimits(context.Background(), home, now.Add(time.Hour)); !errors.Is(err, ErrCodexLimitsBusy) {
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
// a cached window past its reset never is.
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
	if err := RefreshCodexLimits(context.Background(), home, now); err != nil {
		t.Fatal(err)
	}
	q := ReadCodexLimits(now, home)
	if q.Source() != "codex app-server" || !q.AsOf.Equal(now) || q.Model != "gpt-6.1-sol" {
		t.Fatalf("newer app-server read not shown: %+v", q)
	}
	if q := ReadCodexLimits(now.Add(2*time.Hour), home); q.Source() == "codex app-server" {
		t.Fatalf("a cached read whose windows reset is still shown: %+v", q)
	}
}

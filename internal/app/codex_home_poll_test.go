package app

import (
	"context"
	"sync/atomic"
	"testing"
	"time"

	"github.com/Zen1th53/marshal/internal/usage"
)

// codexHomeCounters counts one Codex home job's reads and app-server
// refreshes.
type codexHomeCounters struct {
	reads, refreshes atomic.Int64
	refreshed        chan struct{}
}

func countedCodexHome(c *codexHomeCounters, job QuotaJob, left float64) QuotaJob {
	c.refreshed = make(chan struct{}, 8)
	job.Provider, job.AutoRefresh = "codex", true
	job.Read = func(_ context.Context, now time.Time) usage.Quota {
		c.reads.Add(1)
		return codexHomeQuota(job.Label, left, now)
	}
	job.Refresh = func(context.Context, time.Time) (bool, error) {
		c.refreshes.Add(1)
		select {
		case c.refreshed <- struct{}{}:
		default:
		}
		return false, nil
	}
	return job
}

func waitFor(t *testing.T, what string, cond func() bool) {
	t.Helper()
	deadline := time.Now().Add(2 * time.Second)
	for !cond() {
		if time.Now().After(deadline) {
			t.Fatalf("timed out waiting for %s", what)
		}
		time.Sleep(time.Millisecond)
	}
}

// Only the Codex home in use is read on the short schedule and refreshed
// from app-server. A listed home not in use is read once at start, then
// every codexOtherHomeEvery, and never starts app-server by itself. Put in
// use, it takes over the short schedule at once.
func TestCodexHomeNotInUseIsReadSlowlyWithoutAppServer(t *testing.T) {
	var a, b codexHomeCounters
	jobs := []QuotaJob{
		countedCodexHome(&a, QuotaJob{Label: "~/.codex", Home: "/homes/a", Every: 5 * time.Millisecond}, 80),
		countedCodexHome(&b, QuotaJob{Account: "~/.codex-5", Label: "~/.codex-5", Home: "/homes/b", Every: 5 * time.Millisecond}, 60),
	}
	off := false
	service := NewPollingServiceWithOptions(PollingOptions{QuotaJobs: jobs, CodexAutoSwitch: &off,
		SetCodexHome: func(string) {}})
	service.Start(t.Context())
	t.Cleanup(service.Stop)
	waitFor(t, "the home in use to be read on schedule", func() bool { return a.reads.Load() >= 10 && a.refreshes.Load() >= 10 })
	if got := b.reads.Load(); got != 1 {
		t.Fatalf("home not in use read %d times on the short schedule, want once at start", got)
	}
	if got := b.refreshes.Load(); got != 0 {
		t.Fatalf("home not in use started app-server %d times", got)
	}
	if _, err := service.UseCodexHome("~/.codex-5"); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "the home put in use to take over the schedule", func() bool { return b.reads.Load() >= 5 && b.refreshes.Load() >= 5 })
	// The home no longer in use may finish the tick it was in, then stops.
	time.Sleep(100 * time.Millisecond)
	reads, refreshes := a.reads.Load(), a.refreshes.Load()
	time.Sleep(100 * time.Millisecond)
	if a.reads.Load() != reads || a.refreshes.Load() != refreshes {
		t.Fatalf("the home no longer in use kept the short schedule: reads %d→%d, refreshes %d→%d", reads, a.reads.Load(), refreshes, a.refreshes.Load())
	}
	// The owner's refresh still reaches every home.
	for _, r := range service.RefreshLimits() {
		<-r.Result
	}
	if a.refreshes.Load() == refreshes {
		t.Fatal("RefreshLimits did not refresh the home not in use")
	}
}

// When the home in use runs low, the other homes are refreshed from
// app-server once, so an automatic switch has current readings to choose
// from; not again within usage.CodexAppServerEvery.
func TestLowCodexHomeRefreshesTheOtherHomes(t *testing.T) {
	now := time.Now()
	var a, b codexHomeCounters
	jobs := []QuotaJob{
		countedCodexHome(&a, QuotaJob{Label: "~/.codex", Home: "/homes/a", Every: time.Hour}, 80),
		countedCodexHome(&b, QuotaJob{Account: "~/.codex-5", Label: "~/.codex-5", Home: "/homes/b", Every: time.Hour}, 60),
	}
	on := true
	service := NewPollingServiceWithOptions(PollingOptions{QuotaJobs: jobs, CodexAutoSwitch: &on,
		SetCodexHome: func(string) {}})
	service.Start(t.Context())
	t.Cleanup(service.Stop)
	waitFor(t, "both homes' first reads", func() bool { return a.reads.Load() == 1 && b.reads.Load() == 1 })
	if b.refreshes.Load() != 0 {
		t.Fatal("the home not in use started app-server at start")
	}
	service.publishQuota(0, jobs[0], codexHomeQuota("~/.codex", 40, now), now)
	select {
	case <-b.refreshed:
		t.Fatal("other homes refreshed while the home in use has room")
	case <-time.After(30 * time.Millisecond):
	}
	service.publishQuota(0, jobs[0], codexHomeQuota("~/.codex", 8, now), now)
	select {
	case <-b.refreshed:
	case <-time.After(2 * time.Second):
		t.Fatal("the other home was not refreshed when the home in use ran low")
	}
	service.publishQuota(0, jobs[0], codexHomeQuota("~/.codex", 7, now.Add(time.Minute)), now.Add(time.Minute))
	select {
	case <-b.refreshed:
		t.Fatal("the other home was refreshed again within CodexAppServerEvery")
	case <-time.After(30 * time.Millisecond):
	}
	if service.CodexHomeLabel() != "~/.codex" {
		t.Fatalf("switched away from a home with room: %s", service.CodexHomeLabel())
	}
}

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
	return countedCodexHomeReading(c, job, func(now time.Time) usage.Quota { return codexHomeQuota(job.Label, left, now) })
}

func countedCodexHomeReading(c *codexHomeCounters, job QuotaJob, read func(time.Time) usage.Quota) QuotaJob {
	c.refreshed = make(chan struct{}, 8)
	job.Provider, job.AutoRefresh = "codex", true
	job.Read = func(_ context.Context, now time.Time) usage.Quota {
		c.reads.Add(1)
		return read(now)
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

func TestCodexCandidateAgesBetweenPolls(t *testing.T) {
	now := time.Now()
	for _, left := range []float64{8, 1} {
		var set []string
		s, jobs := codexHomeService(t, true, &set)
		s.quotaJobs[1].Refresh = func(context.Context, time.Time) (bool, error) { return true, nil }
		spare := codexHomeQuota(jobs[1].Label, 60, now)
		spare.Plan = "Pro"
		spare.Windows[0].ObservedAt = now.Add(-usage.FreshFor + time.Minute)
		s.publishQuota(1, jobs[1], spare, now)
		if spare.CodexStaleAt(now) {
			t.Fatal("spare was still current at its last poll")
		}
		later := now.Add(2 * time.Minute)
		s.publishQuota(0, jobs[0], codexHomeQuota(jobs[0].Label, left, later), later)
		if len(set) != 0 || len(s.kicks[1]) != 1 {
			t.Fatalf("at %g%% left, switched to %v, queued %d refreshes, want only one refresh", left, set, len(s.kicks[1]))
		}
	}
}

// When the home in use runs low, the other homes that a refresh could make a
// candidate (here a stale reading with room) are refreshed from app-server
// once, so an automatic switch has current readings to choose from; not
// again within usage.CodexAppServerEvery. A home read as spent until its
// reset, and a home with a current reading, are not refreshed.
func TestLowCodexHomeRefreshesTheOtherHomes(t *testing.T) {
	// Later than the pollers' own first reads, so these readings are newer.
	now := time.Now().Add(time.Minute)
	var a, stale, spent, current codexHomeCounters
	jobs := []QuotaJob{
		countedCodexHome(&a, QuotaJob{Label: "~/.codex", Home: "/homes/a", Every: time.Hour}, 80),
		countedCodexHomeReading(&stale, QuotaJob{Account: "~/.codex-2", Label: "~/.codex-2", Home: "/homes/b", Every: time.Hour}, func(at time.Time) usage.Quota {
			q := codexHomeQuota("~/.codex-2", 60, at)
			q.Stale = true
			return q
		}),
		countedCodexHome(&spent, QuotaJob{Account: "~/.codex-3", Label: "~/.codex-3", Home: "/homes/c", Every: time.Hour}, 0),
		countedCodexHome(&current, QuotaJob{Account: "~/.codex-4", Label: "~/.codex-4", Home: "/homes/d", Every: time.Hour}, 50),
	}
	on := true
	service := NewPollingServiceWithOptions(PollingOptions{QuotaJobs: jobs, CodexAutoSwitch: &on,
		SetCodexHome: func(string) {}})
	service.Start(t.Context())
	t.Cleanup(service.Stop)
	waitFor(t, "every home's first read", func() bool {
		return a.reads.Load() == 1 && stale.reads.Load() == 1 && spent.reads.Load() == 1 && current.reads.Load() == 1
	})
	quiet := func(c *codexHomeCounters, what string) {
		t.Helper()
		select {
		case <-c.refreshed:
			t.Fatal(what)
		case <-time.After(30 * time.Millisecond):
		}
	}
	quiet(&stale, "a home not in use started app-server at start")
	service.publishQuota(0, jobs[0], codexHomeQuota("~/.codex", 40, now), now)
	quiet(&stale, "other homes refreshed while the home in use has room")
	// The home in use runs low but still has room: no switch, and the
	// homes a refresh could make candidates are refreshed.
	service.publishQuota(0, jobs[0], codexHomeQuota("~/.codex", 8, now), now)
	select {
	case <-stale.refreshed:
	case <-time.After(2 * time.Second):
		t.Fatal("the home with a stale reading was not refreshed when the home in use ran low")
	}
	quiet(&spent, "a home spent until its reset was refreshed")
	quiet(&current, "a home with a current reading was refreshed")
	service.publishQuota(0, jobs[0], codexHomeQuota("~/.codex", 7, now.Add(time.Minute)), now.Add(time.Minute))
	quiet(&stale, "the stale home was refreshed again within CodexAppServerEvery")
	if service.CodexHomeLabel() != "~/.codex" {
		t.Fatalf("switched away from a home with room: %s", service.CodexHomeLabel())
	}
}

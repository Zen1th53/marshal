package app

import (
	"context"
	"sync/atomic"
	"testing"
	"time"

	"github.com/Zen1th53/marshal/internal/usage"
)

// A retained last-good snapshot must not outlive its windows' reset times:
// a failed read after the reset leaves no window that blocks dispatch.
func TestPublishQuotaBlanksRetainedWindowsAfterTheirReset(t *testing.T) {
	now := time.Date(2026, 12, 1, 10, 0, 0, 0, time.UTC)
	job := QuotaJob{Provider: "agy"}
	service := NewPollingServiceWithOptions(PollingOptions{QuotaJobs: []QuotaJob{job}})
	service.publishQuota(0, job, usage.Quota{Known: true, AsOf: now, Windows: []usage.Window{
		{Label: "Gemini 5h", LeftPercent: 0, ResetsAt: now.Add(time.Minute)},
		{Label: "Gemini wk", LeftPercent: 60, ResetsAt: now.Add(48 * time.Hour)},
	}}, now)
	later := now.Add(2 * time.Hour)
	service.publishQuota(0, job, usage.Quota{Err: "The provider limit read timed out."}, later)
	q := service.Quotas()[0]
	if !q.Known || !q.Stale || q.Err == "" {
		t.Fatalf("a failed read did not keep the last good figures, marked stale: %+v", q)
	}
	for _, w := range q.Windows {
		if w.Known() && !w.ResetsAt.After(later) {
			t.Fatalf("a window past its reset was kept: %+v", w)
		}
	}
	if win, ok := q.Binding(); !ok || win.LeftPercent != 60 {
		t.Fatalf("binding after the 5h reset = %+v %v, want the weekly 60%%", win, ok)
	}
	// Every window reset: nothing is left to show or to block dispatch.
	gone := later.Add(72 * time.Hour)
	service.publishQuota(0, job, usage.Quota{Err: "The provider limit read timed out."}, gone)
	q = service.Quotas()[0]
	if _, ok := q.Binding(); ok || q.Known {
		t.Fatalf("a snapshot whose windows all reset is still known: %+v", q)
	}
}

// Signing out, a reset, or a report not written yet is the provider's state,
// not a failed read: it replaces the old figures and is not marked stale.
func TestPublishQuotaPublishesProviderStatesAsTheyAre(t *testing.T) {
	now := time.Date(2026, 12, 1, 10, 0, 0, 0, time.UTC)
	good := usage.Quota{Known: true, AsOf: now, Offer: []usage.ModelGroup{{Name: "Gemini", Offered: true}},
		Windows: []usage.Window{{Label: "Gemini 5h", LeftPercent: 40, ResetsAt: now.Add(time.Hour)}}}
	for _, reason := range []string{usage.ReasonNotSignedIn, usage.ReasonReset, usage.ReasonNoFile,
		usage.ReasonNotReported, usage.ReasonStale, usage.NotExposed} {
		job := QuotaJob{Provider: "agy"}
		service := NewPollingServiceWithOptions(PollingOptions{QuotaJobs: []QuotaJob{job}})
		service.publishQuota(0, job, good, now)
		service.publishQuota(0, job, usage.Quota{Reason: reason}, now.Add(time.Minute))
		q := service.Quotas()[0]
		if q.Known || q.Reason != reason || q.Err != "" || q.Stale || len(q.Windows) != 0 || len(q.Offer) != 0 {
			t.Errorf("%s: published %+v, want the state with no old figures", reason, q)
		}
	}
	// A first reading with no figures yet is not a failed read either.
	job := QuotaJob{Provider: "claude"}
	service := NewPollingServiceWithOptions(PollingOptions{QuotaJobs: []QuotaJob{job}})
	service.publishQuota(0, job, usage.Quota{Reason: usage.ReasonNoFile}, now)
	if q := service.Quotas()[0]; q.Err != "" || q.Stale {
		t.Fatalf("a report not written yet reads as a failed read: %+v", q)
	}
	// A parse failure is a failed read: the last good figures stay, stale.
	service.publishQuota(0, job, good, now)
	service.publishQuota(0, job, usage.Quota{Reason: usage.ReasonMalformed}, now.Add(time.Minute))
	if q := service.Quotas()[0]; !q.Known || !q.Stale || q.Err == "" {
		t.Fatalf("a malformed report dropped the last good figures: %+v", q)
	}
}

// A refresh-only read (Codex's app-server) never runs on the schedule; it
// runs once per RefreshLimits, on the account's own poller, before a read.
func TestRefreshLimitsRunsTheRefreshOnlyWhenAsked(t *testing.T) {
	var refreshes, reads atomic.Int64
	refreshed := make(chan struct{}, 4)
	job := QuotaJob{Provider: "codex", Every: 5 * time.Millisecond,
		Read: func(context.Context, time.Time) usage.Quota {
			reads.Add(1)
			return usage.Quota{Reason: usage.ReasonNoFile}
		},
		Refresh: func(context.Context, time.Time) (bool, error) {
			refreshes.Add(1)
			refreshed <- struct{}{}
			return true, nil
		}}
	service := NewPollingServiceWithOptions(PollingOptions{QuotaJobs: []QuotaJob{job, {Provider: "claude", Every: time.Hour,
		Read: func(context.Context, time.Time) usage.Quota { return usage.Quota{Reason: usage.ReasonNoFile} }}}})
	service.Start(t.Context())
	t.Cleanup(service.Stop)
	deadline := time.Now().Add(time.Second)
	for reads.Load() < 5 && time.Now().Before(deadline) {
		time.Sleep(time.Millisecond)
	}
	if reads.Load() < 5 || refreshes.Load() != 0 {
		t.Fatalf("scheduled reads %d, refreshes %d: the refresh must not run on the schedule", reads.Load(), refreshes.Load())
	}
	service.RefreshLimits()
	select {
	case <-refreshed:
	case <-time.After(time.Second):
		t.Fatal("RefreshLimits did not run the refresh")
	}
	before := reads.Load()
	for reads.Load() == before && time.Now().Before(deadline.Add(time.Second)) {
		time.Sleep(time.Millisecond)
	}
	if reads.Load() == before {
		t.Fatal("no read followed the refresh")
	}
	if refreshes.Load() != 1 {
		t.Fatalf("refreshes = %d, want 1", refreshes.Load())
	}
}

func TestQuotaRefreshWithoutChangeDoesNotReread(t *testing.T) {
	reads, refreshed := make(chan struct{}, 4), make(chan struct{}, 4)
	service := NewPollingServiceWithOptions(PollingOptions{QuotaJobs: []QuotaJob{{
		Provider: "codex", Every: time.Hour,
		Read: func(context.Context, time.Time) usage.Quota {
			reads <- struct{}{}
			return usage.Quota{Reason: usage.ReasonNoFile}
		},
		Refresh: func(context.Context, time.Time) (bool, error) {
			refreshed <- struct{}{}
			return false, nil
		},
	}}})
	service.Start(t.Context())
	t.Cleanup(service.Stop)
	<-reads
	for range 2 {
		service.RefreshLimits()
		<-refreshed
	}
	select {
	case <-reads:
		t.Fatal("refresh on cooldown triggered an unscheduled file read")
	case <-time.After(50 * time.Millisecond):
	}
}

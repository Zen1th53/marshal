package app

import (
	"bytes"
	"context"
	"log/slog"
	"strings"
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
	if len(q.Windows) != 2 || q.Windows[0].LeftPercent != 100 || q.Windows[1].LeftPercent != 60 {
		t.Fatalf("want reset 5h and unchanged weekly capacity: %+v", q.Windows)
	}
	if win, ok := q.Binding(); !ok || win.LeftPercent != 60 {
		t.Fatalf("binding after the 5h reset = %+v %v, want the weekly 60%%", win, ok)
	}
	// Every window reset: both windows are full.
	gone := later.Add(72 * time.Hour)
	service.publishQuota(0, job, usage.Quota{Err: "The provider limit read timed out."}, gone)
	q = service.Quotas()[0]
	if w, ok := q.Binding(); !ok || !q.Known || w.LeftPercent != 100 || len(q.Windows) != 2 || q.Windows[0].LeftPercent != 100 || q.Windows[1].LeftPercent != 100 {
		t.Fatalf("expected full capacity after both resets: %+v", q)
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

// An extra Codex home that publishes before the active one never stands in
// for the account workers run with: until the active home's read lands,
// dispatch reads codex as unknown.
func TestExtraHomeNeverStandsInForDispatch(t *testing.T) {
	now := time.Date(2026, 12, 1, 10, 0, 0, 0, time.UTC)
	release := make(chan struct{})
	t.Cleanup(func() {
		select {
		case <-release:
		default:
			close(release)
		}
	})
	active := QuotaJob{Provider: "codex", Label: "~/.codex", Home: "/homes/a", Every: time.Hour, Timeout: time.Hour,
		Read: func(ctx context.Context, _ time.Time) usage.Quota {
			select {
			case <-release:
			case <-ctx.Done():
			}
			return usage.Quota{Known: true, AsOf: now, Windows: []usage.Window{{Label: "5h", LeftPercent: 80, ResetsAt: now.Add(time.Hour)}}}
		}}
	extra := QuotaJob{Provider: "codex", Account: "~/.codex-2", Label: "~/.codex-2", Home: "/homes/b", Every: time.Hour,
		Read: func(context.Context, time.Time) usage.Quota {
			return usage.Quota{Known: true, AsOf: now, Windows: []usage.Window{{Label: "5h", LeftPercent: 0, ResetsAt: now.Add(time.Hour)}}}
		}}
	service := NewPollingServiceWithOptions(PollingOptions{QuotaJobs: []QuotaJob{active, extra}, Now: func() time.Time { return now }})
	service.Start(t.Context())
	t.Cleanup(service.Stop)
	deadline := time.Now().Add(2 * time.Second)
	qs := service.Quotas()
	for (len(qs) != 2 || !qs[1].Known) && time.Now().Before(deadline) {
		time.Sleep(time.Millisecond)
		qs = service.Quotas()
	}
	if len(qs) != 2 || qs[1].Account != extra.Account || !qs[1].Known {
		t.Fatalf("snapshot = %+v, want both homes with the extra home's reading published", qs)
	}
	if q, ok := usage.DispatchQuota(qs, "codex"); !ok || q.Label != active.Label || q.Known {
		t.Fatalf("dispatch quota = %+v (%v), want the unread active home %q", q, ok, active.Label)
	}
	if got := usage.DispatchQuotas(qs); len(got) != 1 || got[0].Label != active.Label || got[0].Known {
		t.Fatalf("dispatch quotas = %+v, want only the unread active home %q", got, active.Label)
	}
	if text, low := PlanQuotaText(qs, []string{"codex"}, 1, now); low || !strings.Contains(text, "codex limit unknown") {
		t.Fatalf("plan text = %q, low %v", text, low)
	}
	if notes := LowQuotaNotes(qs, map[string]int{"codex": 2}, map[string]LimitWarned{}, now); len(notes) != 0 {
		t.Fatalf("warned about the extra home: %q", notes)
	}
	close(release)
	deadline = time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		if q, ok := usage.DispatchQuota(service.Quotas(), "codex"); ok && q.Label == active.Label {
			if win, known := q.BindingAt(now); known && win.LeftPercent == 80 {
				return
			}
		}
		time.Sleep(time.Millisecond)
	}
	t.Fatal("the active home's read never became the dispatch quota")
}

func TestQuotaPollerRefreshesOnScheduleAndWorkerFinish(t *testing.T) {
	for _, tc := range []struct {
		name   string
		every  time.Duration
		worker bool
	}{
		{"schedule", 10 * time.Millisecond, false},
		{"worker", time.Hour, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			reads := make(chan int, 1)
			var refreshes int
			service := NewPollingServiceWithOptions(PollingOptions{QuotaJobs: []QuotaJob{
				{Provider: "codex", AutoRefresh: true, Every: tc.every,
					Refresh: func(context.Context, time.Time) (bool, error) {
						refreshes++
						return true, nil
					},
					Read: func(ctx context.Context, now time.Time) usage.Quota {
						select {
						case reads <- refreshes:
						case <-ctx.Done():
						}
						return usage.Quota{Reason: usage.ReasonNotReported, ReadAt: now}
					},
				},
			}})
			service.Start(t.Context())
			defer service.Stop()
			wait := func(want int) {
				t.Helper()
				select {
				case got := <-reads:
					if got != want {
						t.Fatalf("read followed %d refreshes, want %d", got, want)
					}
				case <-time.After(time.Second):
					t.Fatal("quota read never ran")
				}
			}
			wait(1)
			if tc.worker {
				service.WorkerFinished("codex")
			}
			wait(2)
		})
	}
}

func TestPublishQuotaLogsRepeatedFailureOnce(t *testing.T) {
	var log bytes.Buffer
	previous := slog.Default()
	slog.SetDefault(slog.New(slog.NewTextHandler(&log, nil)))
	t.Cleanup(func() { slog.SetDefault(previous) })

	job := QuotaJob{Provider: "claude"}
	service := NewPollingServiceWithOptions(PollingOptions{QuotaJobs: []QuotaJob{job}})
	now := time.Now()
	for _, delay := range []time.Duration{0, time.Minute} {
		service.publishQuota(0, job, usage.Quota{Reason: usage.ReasonQuotaFailed, Err: "usage endpoint returned HTTP 503"}, now.Add(delay))
	}
	if got := log.String(); strings.Count(got, "provider limit read failed") != 1 || !strings.Contains(got, "HTTP 503") {
		t.Fatalf("quota failure log: %q", got)
	}
}

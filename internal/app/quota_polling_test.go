package app

import (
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

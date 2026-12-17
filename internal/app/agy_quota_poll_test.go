package app

import (
	"context"
	"sync/atomic"
	"testing"
	"time"

	"github.com/Zen1th53/marshal/internal/usage"
)

func setAgyEnabled(t *testing.T, r *Runtime, enabled bool) {
	t.Helper()
	saved, err := r.store.GetMarshalSettings(t.Context(), r.ProjectID())
	if err != nil {
		t.Fatal(err)
	}
	if err := saved.Value.SetProviderEnabled("agy", enabled); err != nil {
		t.Fatal(err)
	}
	if _, err := r.store.SetMarshalSettings(t.Context(), r.ProjectID(), saved.Value, saved.Revision); err != nil {
		t.Fatal(err)
	}
}

// With agy turned off in the project, its limits are never read from the
// CLI: the job publishes its disabled reading instead. Turned on again, the
// next look reads agy.
func TestAgyLimitsAreNotReadWhileAgyIsOff(t *testing.T) {
	r := openNetpolRuntime(t)
	setAgyEnabled(t, r, false)
	var reads, looks atomic.Int64
	job := QuotaJob{Provider: "agy", Every: 5 * time.Millisecond,
		Read: func(_ context.Context, now time.Time) usage.Quota {
			reads.Add(1)
			return usage.Quota{Provider: "agy", ReadAt: now, Reason: usage.ReasonNotSignedIn}
		},
		whenDisabled: func(now time.Time) usage.Quota {
			looks.Add(1)
			return usage.Quota{Provider: "agy", ReadAt: now, Reason: usage.ReasonDisabled}
		}}
	service := NewPollingServiceWithOptions(PollingOptions{QuotaJobs: []QuotaJob{job}})
	service.runtime = r
	service.Start(t.Context())
	t.Cleanup(service.Stop)
	waitFor(t, "looks while agy is off", func() bool { return looks.Load() >= 5 })
	if n := reads.Load(); n != 0 {
		t.Fatalf("agy limits read %d times while agy is off", n)
	}
	if q, ok := usage.DispatchQuota(service.Quotas(), "agy"); !ok || q.Reason != usage.ReasonDisabled || q.Err != "" {
		t.Fatalf("agy while off = %+v (%v)", q, ok)
	}
	setAgyEnabled(t, r, true)
	waitFor(t, "a read once agy is on", func() bool { return reads.Load() >= 1 })
}

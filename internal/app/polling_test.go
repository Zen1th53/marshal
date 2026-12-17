package app

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"

	"github.com/Zen1th53/marshal/internal/app/control"
	"github.com/Zen1th53/marshal/internal/hostwatch"
	"github.com/Zen1th53/marshal/internal/usage"
)

type countingHostPoller struct{ reads atomic.Int32 }

func (p *countingHostPoller) Read(context.Context) (hostwatch.Sample, error) {
	p.reads.Add(1)
	return hostwatch.Sample{At: time.Now()}, nil
}

func TestPollingServicePollsWithoutSubscribers(t *testing.T) {
	var reads atomic.Int32
	host := &countingHostPoller{}
	service := NewPollingServiceWithOptions(PollingOptions{
		QuotaJobs: []QuotaJob{{Provider: "codex", Every: 5 * time.Millisecond, Read: func(context.Context, time.Time) usage.Quota {
			reads.Add(1)
			return usage.Quota{Known: true}
		}}},
		Host:      host,
		HostEvery: 5 * time.Millisecond,
	})
	ctx, cancel := context.WithCancel(context.Background())
	service.Start(ctx)
	deadline := time.Now().Add(time.Second)
	for (reads.Load() < 3 || host.reads.Load() < 3) && time.Now().Before(deadline) {
		time.Sleep(time.Millisecond)
	}
	cancel()
	service.Stop()
	if got := reads.Load(); got < 3 {
		t.Fatalf("polls without subscribers = %d, want at least 3", got)
	}
	if got := host.reads.Load(); got < 3 {
		t.Fatalf("host polls without subscribers = %d, want at least 3", got)
	}
	if ProviderQuotaPollEvery != 30*time.Second {
		t.Fatalf("provider quota cadence = %s, want 30s", ProviderQuotaPollEvery)
	}
	latest, ok := service.Latest()
	if !ok || len(latest.Quotas) != 1 || latest.Quotas[0].Provider != "codex" || latest.Host == nil {
		t.Fatalf("latest observation = %+v, ok=%v", latest, ok)
	}
}

func TestPollingServicePublishesImmutableObservations(t *testing.T) {
	hub := control.NewHub("poll-test", 4)
	service := NewPollingServiceWithOptions(PollingOptions{
		Hub: hub,
		QuotaJobs: []QuotaJob{{Provider: "codex", Every: time.Hour, Read: func(context.Context, time.Time) usage.Quota {
			return usage.Quota{Known: true, Windows: []usage.Window{{Label: "wk", LeftPercent: 41}}}
		}}},
	})
	sub, err := service.Subscribe(context.Background(), service.Cursor())
	if err != nil {
		t.Fatal(err)
	}
	defer sub.Close()
	ctx, cancel := context.WithCancel(context.Background())
	service.Start(ctx)
	defer func() {
		cancel()
		service.Stop()
	}()

	select {
	case event := <-sub.Events():
		if event.Kind != control.ObservationPublished || event.Observation == nil {
			t.Fatalf("event = %+v", event)
		}
		event.Observation.Quotas[0].Windows[0].LeftPercent = 0
		latest, ok := service.Latest()
		if !ok || latest.Quotas[0].Windows[0].LeftPercent != 41 {
			t.Fatalf("subscriber mutated service observation: %+v", latest)
		}
	case <-time.After(time.Second):
		t.Fatal("no observation published")
	}
}

func TestHostObservationCopiesMutableTelemetry(t *testing.T) {
	hub := control.NewHub("host-copy-test", 2)
	sub, err := hub.Subscribe(context.Background(), hub.Cursor())
	if err != nil {
		t.Fatal(err)
	}
	defer sub.Close()
	sample := hostwatch.Sample{At: time.Now(), CPUCoreTempC: map[string]float64{"0": 48}}
	hub.PublishObservation(control.Observation{Host: &control.HostObservation{Sample: sample}})
	event := <-sub.Events()
	event.Observation.Host.Sample.CPUCoreTempC["0"] = 99
	latest, ok := hub.LatestObservation()
	if !ok || latest.Host.Sample.CPUCoreTempC["0"] != 48 {
		t.Fatalf("subscriber mutated host sample: %+v", latest)
	}
}

func TestPollingServiceRetainsWarningDedupeState(t *testing.T) {
	service := NewPollingServiceWithOptions(PollingOptions{})
	now := time.Date(2026, 11, 19, 12, 0, 0, 0, time.UTC)
	quotas := []usage.Quota{{
		Provider: "codex",
		Known:    true,
		Windows:  []usage.Window{{Label: "wk", LeftPercent: 12, ResetsAt: now.Add(time.Hour)}},
	}}
	if got := service.LowQuotaNotes(quotas, nil, now); len(got) != 1 {
		t.Fatalf("first warning = %q", got)
	}
	if got := service.LowQuotaNotes(quotas, nil, now.Add(time.Minute)); len(got) != 0 {
		t.Fatalf("warning repeated after client reattachment = %q", got)
	}
	if !service.MarkPlanNoted("run:plan") || service.MarkPlanNoted("run:plan") {
		t.Fatal("plan warning dedupe did not hold")
	}
}

func TestQuotaPollerKeepsLastGoodPerAccountAndPublishesOnlyChanges(t *testing.T) {
	now := time.Date(2026, 12, 1, 12, 0, 0, 0, time.UTC)
	jobs := []QuotaJob{{Provider: "codex"}, {Provider: "codex", Account: "work"}}
	service := NewPollingServiceWithOptions(PollingOptions{QuotaJobs: jobs})
	good := usage.Quota{
		Known: true, AsOf: now, From: "codex session log",
		Windows: []usage.Window{{Label: "5h", LeftPercent: 0.9, ResetsAt: now.Add(time.Hour)}},
	}
	service.publishQuota(0, jobs[0], good, now)
	service.publishQuota(1, jobs[1], good, now)
	bad := usage.Quota{Err: "Could not read the limits."}
	later := now.Add(30 * time.Second)
	older := good
	older.AsOf = now.Add(-time.Minute)
	service.publishQuota(0, jobs[0], older, later)
	if stale := service.Quotas()[0]; !stale.Stale || stale.AsOf != now || stale.Err == "" {
		t.Fatalf("an older fallback replaced a newer reading: %+v", stale)
	}
	service.publishQuota(0, jobs[0], bad, later)
	qs := service.Quotas()
	if len(qs) != 2 || !qs[0].Known || !qs[0].Stale || qs[0].Err != bad.Err || qs[0].ReadAt != later ||
		qs[0].AsOf != now || qs[0].Source() != good.From || qs[0].Windows[0].LeftPercent != 0.9 {
		t.Fatalf("last good figures: %+v", qs)
	}
	if qs[1].Account != "work" || qs[1].Err != "" || qs[1].Stale || qs[1].ReadAt != now {
		t.Fatalf("read from another account changed: %+v", qs[1])
	}
	before := service.Cursor()
	service.publishQuota(0, jobs[0], bad, later)
	if after := service.Cursor(); before != after {
		t.Fatalf("unchanged snapshot advanced the cursor: %v to %v", before, after)
	}
	good.AsOf = later
	service.publishQuota(0, jobs[0], good, later)
	if recovered := service.Quotas()[0]; recovered.Err != "" || recovered.Stale || recovered.AsOf != later {
		t.Fatalf("successful retry did not clear error: %+v", recovered)
	}
	afterReset := now.Add(2 * time.Hour)
	service.publishQuota(0, jobs[0], bad, afterReset)
	historical := service.Quotas()
	// The window reset before this failed read and has full capacity again.
	if len(historical[0].Windows) != 1 || historical[0].Windows[0].LeftPercent != 100 || !historical[0].Known {
		t.Fatalf("reset window should be full after a failed read: %+v", historical[0])
	}
	if notes := service.LowQuotaNotes(historical, nil, afterReset); len(notes) != 0 {
		t.Fatalf("historical figures warned about a finished window: %v", notes)
	}
	if _, low := PlanQuotaText(historical, []string{"codex"}, 1, afterReset); low {
		t.Fatal("plan used a historical figure after reset")
	}
}

func TestQuotaPollerDoesNotQueueAnotherReadDuringAStall(t *testing.T) {
	var calls atomic.Int64
	unblock := make(chan struct{})
	defer close(unblock)
	now := time.Date(2026, 12, 1, 12, 0, 0, 0, time.UTC)
	service := NewPollingServiceWithOptions(PollingOptions{
		Now: func() time.Time { return now },
		QuotaJobs: []QuotaJob{{Provider: "claude", Every: time.Millisecond, Timeout: 5 * time.Millisecond, Read: func(context.Context, time.Time) usage.Quota {
			calls.Add(1)
			<-unblock
			return usage.Quota{}
		}}},
	})
	sub, err := service.Subscribe(t.Context(), service.Cursor())
	if err != nil {
		t.Fatal(err)
	}
	defer sub.Close()
	service.Start(t.Context())
	t.Cleanup(service.Stop)
	select {
	case event := <-sub.Events():
		q := event.Observation.Quotas[0]
		if q.ReadAt != now || q.Err != "The provider limit read timed out." {
			t.Fatalf("stalled read = %+v", q)
		}
	case <-time.After(time.Second):
		t.Fatal("stalled read did not publish a deadline")
	}
	select {
	case event := <-sub.Events():
		t.Fatalf("a second read published before the first finished: %+v", event)
	case <-time.After(30 * time.Millisecond):
		if calls.Load() != 1 {
			t.Fatalf("concurrent reads = %d, want 1", calls.Load())
		}
	}
}

func TestProviderQuotaJobsUseConfiguredCodexHomeAndReadOnlyQuota(t *testing.T) {
	root, bin := t.TempDir(), t.TempDir()
	t.Setenv("HOME", t.TempDir())
	t.Setenv("XDG_CACHE_HOME", t.TempDir())
	t.Setenv("PATH", bin)
	t.Setenv("CODEX_HOME", "selected-codex")
	t.Setenv("MARSHAL_NO_USAGE_PROBES", "")
	canonicalRoot, err := filepath.EvalSymlinks(root)
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("EXPECTED_CODEX_HOME", filepath.Join(canonicalRoot, "selected-codex"))
	binary := `#!/bin/sh
set -eu
[ "$1" = app-server ] && [ "$CODEX_HOME" = "$EXPECTED_CODEX_HOME" ]
IFS= read -r request
case "$request" in *'"method":"initialize"'*) ;; *) exit 1 ;; esac
printf '%s\n' '{"id":1,"result":{}}'
IFS= read -r request
[ "$request" = '{"method":"initialized"}' ]
IFS= read -r request
case "$request" in *'"method":"account/rateLimits/read"'*) ;; *) exit 1 ;; esac
printf '%s\n' '{"id":2,"result":{"rateLimits":{"primary":{"usedPercent":35,"windowDurationMins":300,"resetsAt":4102444800}}}}'
`
	if err := os.WriteFile(filepath.Join(bin, "codex"), []byte(binary), 0o700); err != nil {
		t.Fatal(err)
	}
	for _, job := range providerQuotaJobs(root) {
		switch job.Provider {
		case "codex":
			now := time.Now()
			// The scheduled read never starts the app-server.
			if quota := job.Read(t.Context(), now); quota.Known || quota.Source() == "codex app-server" {
				t.Fatalf("Codex scheduled read got %+v before any refresh", quota)
			}
			if job.Refresh == nil {
				t.Fatal("Codex job has no explicit refresh")
			}
			if _, err := job.Refresh(t.Context(), now); err != nil {
				t.Fatal(err)
			}
			changed, err := job.Refresh(t.Context(), now.Add(time.Second))
			throttled, ok := errors.AsType[*usage.CodexLimitsCooldown](err)
			if changed || !ok || !throttled.NextRead.Equal(now.Add(usage.CodexAppServerEvery)) {
				t.Fatalf("refresh during cooldown: changed=%t error=%v", changed, err)
			}
			quota := job.Read(t.Context(), now)
			if !quota.Known || quota.From != "codex app-server" || len(quota.Windows) != 1 || quota.Windows[0].LeftPercent != 65 {
				t.Fatalf("Codex collector job got %+v", quota)
			}
		case "agy":
			// The job looks every minute; the agy CLI itself runs only when
			// usage says a read is due (AgyQuotaEvery, or AgyAfterUseEvery
			// after an agy worker finished; agy_backoff_test.go).
			if job.Every != agyQuotaCheckEvery || job.WorkerMinInterval != usage.AgyAfterUseEvery {
				t.Fatalf("agy collector looks every %s, after a worker %s; want %s and %s", job.Every, job.WorkerMinInterval, agyQuotaCheckEvery, usage.AgyAfterUseEvery)
			}
			if usage.AgyQuotaEvery < 2*time.Minute || usage.AgyAfterUseEvery < 2*time.Minute {
				t.Fatalf("agy CLI reads every %s, after use %s: more often than the CLI cache", usage.AgyQuotaEvery, usage.AgyAfterUseEvery)
			}
		case "opencode":
			if quota := job.Read(t.Context(), time.Time{}); quota.Known || quota.Reason != usage.NotExposed {
				t.Fatalf("OpenCode collector job got %+v", quota)
			}
		}
	}
}

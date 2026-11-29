package app

import (
	"context"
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
		ReadQuotas: func(time.Time) []usage.Quota {
			reads.Add(1)
			return []usage.Quota{{Provider: "codex", Known: true}}
		},
		QuotaEvery: 5 * time.Millisecond,
		Host:       host,
		HostEvery:  5 * time.Millisecond,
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
		ReadQuotas: func(time.Time) []usage.Quota {
			return []usage.Quota{{
				Provider: "codex",
				Known:    true,
				Windows:  []usage.Window{{Label: "wk", LeftPercent: 41}},
			}}
		},
		QuotaEvery: time.Hour,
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

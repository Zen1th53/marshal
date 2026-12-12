package tui

import (
	"context"
	"testing"
	"time"

	"github.com/Zen1th53/marshal/internal/app"
	"github.com/Zen1th53/marshal/internal/app/control"
	"github.com/Zen1th53/marshal/internal/hostwatch"
)

// The default TUI attaches a quota-only collector. It publishes no host
// samples, so the screen keeps its own sampler, thermal repair and lane guard.
func TestQuotaOnlyCollectorKeepsTheScreensHostSampler(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	t.Setenv("CODEX_HOME", "")
	w := &Workspace{}
	w.SetPollingService(app.NewQuotaPollingService(""))
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	w.startHostWatch(ctx)
	w.workers.stop()
	w.workers.wg.Wait()
	h := w.hostWatch.Load()
	if h == nil || h.sampler == nil {
		t.Fatalf("host watcher %+v has no sampler: host health, thermal repair and the lane guard never run", h)
	}
	if h.guard == nil {
		t.Fatal("host watcher has no lane guard")
	}
}

func TestPollingObserverResubscribesAndReconcilesThermalGuard(t *testing.T) {
	hub := control.NewHub("fixture", 1)
	w := &Workspace{}
	w.SetPollingService(app.NewPollingServiceWithOptions(app.PollingOptions{Hub: hub}))
	h := newHostWatcher(nil)
	h.guard = &hostLaneGuard{sink: &fakeCapSink{cap: 8}, active: true, applied: 4, announced: true}
	w.hostWatch.Store(h)
	entered, release := make(chan struct{}), make(chan struct{})
	h.facts = func() hostFacts {
		close(entered)
		<-release
		return hostFacts{}
	}
	observed := make(chan struct{}, 4)
	h.changed = func(bool) { observed <- struct{}{} }
	now := time.Now()
	publish := func(at time.Time, hot bool) {
		hub.PublishObservation(control.Observation{Host: &control.HostObservation{
			Sample: hostwatch.Sample{At: at}, State: hostwatch.State{ActiveRules: map[string]bool{ruleThermal: hot}},
		}})
	}
	publish(now, true)
	ctx, cancel := context.WithCancel(t.Context())
	done := make(chan struct{})
	go func() { w.observePolling(ctx); close(done) }()
	defer func() { cancel(); <-done }()
	<-entered
	publish(now.Add(time.Second), true)
	publish(now.Add(2*time.Second), false) // Overflow before this cooling state.
	close(release)
	wait := func() {
		t.Helper()
		select {
		case <-observed:
		case <-time.After(time.Second):
			t.Fatal("host observation was missed")
		}
	}
	wait()
	wait()
	if cap := h.guard.effectiveCap(8); cap != 8 {
		t.Errorf("cool snapshot left a temporary cap of %d", cap)
	}
	publish(now.Add(3*time.Second), false)
	wait()
}

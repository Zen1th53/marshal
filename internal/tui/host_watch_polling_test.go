package tui

import (
	"context"
	"testing"

	"github.com/Zen1th53/marshal/internal/app"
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

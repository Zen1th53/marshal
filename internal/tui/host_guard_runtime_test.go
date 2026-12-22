package tui

import (
	"strings"
	"testing"
	"time"

	"github.com/Zen1th53/marshal/internal/app"
	"github.com/Zen1th53/marshal/internal/marshal"
)

func waitGuard(t *testing.T, what string, ok func() bool) {
	t.Helper()
	for deadline := time.Now().Add(10 * time.Second); !ok(); time.Sleep(2 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatal(what)
		}
	}
}

// heatedPolling is the runtime's host poller over an invented hot machine.
func heatedPolling(t *testing.T) (*app.PollingService, *heatSampler) {
	t.Helper()
	heat := &heatSampler{at: time.Now(), pkg: 96}
	polling := app.NewPollingServiceWithOptions(app.PollingOptions{Host: heat, HostEvery: time.Millisecond})
	polling.Start(t.Context())
	t.Cleanup(polling.Stop)
	waitGuard(t, "the runtime did not notice the heat", func() bool { return polling.HostGuard().Hot })
	return polling, heat
}

// A workspace with no host view, as behind `marshal serve`, starts fewer
// workers on a hot machine and the usual number after it cools.
func TestHotMachineLowersStartsWithoutAScreen(t *testing.T) {
	_, w := settingsWorkspace(t)
	polling, heat := heatedPolling(t)
	w.SetPollingService(polling)
	service, err := w.marshalServiceForProvider("")
	if err != nil {
		t.Fatal(err)
	}
	if w.hostWatch.Load() != nil {
		t.Fatal("this workspace shows a host view; the test proves nothing")
	}
	if n := service.LaneCap(12); n != 6 {
		t.Fatalf("starts capped at %d with no screen, want 6", n)
	}
	heat.set(60)
	waitGuard(t, "the cap stayed after cooling", func() bool { return service.LaneCap(12) == 12 })
}

// The workspace serve opens shows the runtime's readings and takes none itself.
func TestServedWorkspaceUsesTheRuntimeGuard(t *testing.T) {
	w := servedWorkspace(t)
	h := w.hostWatch.Load()
	if h == nil || h.sampler != nil || !w.polling.PublishesHost() {
		t.Fatalf("served workspace: host view %v, runtime readings %v", h, w.polling.PublishesHost())
	}
}

// A run that begins on an already hot machine shows the runtime's number with
// one Activity line, and closing the screen does not lift the runtime's cap.
func TestScreenShowsTheRuntimeGuard(t *testing.T) {
	_, w := settingsWorkspace(t)
	polling, heat := heatedPolling(t)
	w.SetPollingService(polling)
	h := newHostWatcher(nil)
	h.guard = &hostLaneGuard{sink: workspaceLaneCapSink{w}}
	w.hostWatch.Store(h)
	follow := func(what string, ok func(hostGuardView) bool) {
		t.Helper()
		waitGuard(t, what, func() bool {
			if latest, found := polling.Latest(); found {
				w.applyObservation(t.Context(), latest, true)
			}
			return ok(h.snapshot().Guard)
		})
	}
	follow("the screen shows no guard", func(g hostGuardView) bool { return g.Active })
	if g := h.snapshot().Guard; g.Lowered != 0 {
		t.Fatalf("nothing runs, yet the screen shows %+v", g)
	}
	w.mu.Lock()
	w.state.Marshal = &MarshalPanel{RunID: "R-1", State: marshal.Dispatching, run: marshal.Run{State: marshal.Dispatching}}
	w.mu.Unlock()
	_, configured := marshal.EffectiveWorkerLimits(marshal.Settings{})
	want := polling.HostLaneCap(configured)
	follow("the screen shows no lowered number", func(g hostGuardView) bool { return g.Lowered != 0 })
	// Later readings repeat nothing.
	more := 0
	follow("no further reading", func(hostGuardView) bool { more++; return more > 5 })
	if g := h.snapshot().Guard; g.Lowered != want || g.Temporary != want || g.Cap != configured || want >= configured {
		t.Fatalf("screen %+v, runtime %d of %d", g, want, configured)
	}
	lines := func(line string) int {
		w.mu.RLock()
		defer w.mu.RUnlock()
		return strings.Count(w.state.LastOutput, line)
	}
	if n := lines(hotLine(want)); n != 1 {
		t.Fatalf("%d Activity lines about the heat, want 1", n)
	}

	h.guard.stop()
	if h.guard.view().Active || polling.HostLaneCap(configured) != want {
		t.Fatal("closing the screen lifted the runtime's limit")
	}
	follow("a reopened screen shows no guard", func(g hostGuardView) bool { return g.Lowered == want })
	heat.set(60)
	follow("the screen kept the guard after cooling", func(g hostGuardView) bool { return !g.Active && g.Lowered == 0 })
	if n := polling.HostLaneCap(configured); n != configured {
		t.Fatalf("runtime cap %d after cooling", n)
	}
}

// Reviews of a run that is not dispatching are lowered too, and the screen
// says so once.
func TestScreenNotesALoweredReview(t *testing.T) {
	_, w := settingsWorkspace(t)
	polling, _ := heatedPolling(t)
	w.SetPollingService(polling)
	h := newHostWatcher(nil)
	h.guard = &hostLaneGuard{sink: workspaceLaneCapSink{w}}
	w.hostWatch.Store(h)
	w.mu.Lock()
	w.state.Marshal = &MarshalPanel{RunID: "R-1", State: marshal.Reviewing, run: marshal.Run{State: marshal.Reviewing}}
	w.mu.Unlock()
	service, err := w.marshalServiceForProvider("")
	if err != nil {
		t.Fatal(err)
	}
	follow := func(times int) {
		waitGuard(t, "no further reading", func() bool {
			if latest, ok := polling.Latest(); ok {
				w.applyObservation(t.Context(), latest, true)
			}
			times--
			return times <= 0 && h.guard.view().Active
		})
	}
	follow(3)
	if n := service.LaneCap(12); n != 6 {
		t.Fatalf("review slots %d, want 6", n)
	}
	follow(5)
	w.mu.RLock()
	lines := strings.Count(w.state.LastOutput, hotLine(6))
	w.mu.RUnlock()
	if g := h.snapshot().Guard; g.Lowered != 6 || lines != 1 {
		t.Fatalf("screen %+v with %d Activity lines, want 6 and one line", g, lines)
	}
}

package tui

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/Zen1th53/marshal/internal/app/control"
	"github.com/Zen1th53/marshal/internal/board/vm"
	"github.com/Zen1th53/marshal/internal/hostwatch"
	"github.com/Zen1th53/marshal/internal/marshal"
	"github.com/Zen1th53/marshal/internal/tui/board/console"
)

// In Manual the owner starts the workers, so a hot machine is only a warning:
// nothing says that fewer of them start. The same run in Auto starts fewer.
func TestHotMachineInAManualRun(t *testing.T) {
	for _, mode := range []marshal.WorkMode{marshal.WorkModeManual, marshal.WorkModeAuto} {
		t.Run(string(mode), func(t *testing.T) {
			_, w := settingsWorkspace(t)
			settings := marshal.DefaultSettings()
			settings.WorkMode = mode
			w.mu.Lock()
			w.state.Marshal = &MarshalPanel{RunID: "R-1", State: marshal.Dispatching, run: marshal.Run{State: marshal.Dispatching, Settings: settings}}
			w.mu.Unlock()
			s := &heatSampler{at: time.Now(), pkg: 60}
			h := newHostWatcher(s)
			h.policy = hostwatch.DefaultPolicy()
			h.guard = &hostLaneGuard{sink: workspaceLaneCapSink{w}}
			w.hostWatch.Store(h)
			heatSteps(h, s, 96, 35)
			guard, system, top := thermalStates(w)
			said := strings.Contains(top+system.Notice+ruleActivity(w), "starting at most")
			if !guard.Active || !system.ThermalGuard {
				t.Fatalf("the machine is not hot: %+v", guard)
			}
			if manual := mode == marshal.WorkModeManual; said == manual || (guard.Temporary == 0) != manual || (system.ThermalCap == 0) != manual {
				t.Fatalf("says so %t, guard %+v, cap %d, Activity %q\n%s", said, guard, system.ThermalCap, ruleActivity(w), top)
			}
			warning, shown := w.hostWarning(vm.Board{Top: vm.TopBar{WorkMode: string(mode)}})
			if shown != (mode == marshal.WorkModeManual) || shown && !strings.Contains(warning.Reason, "The machine is hot") {
				t.Fatalf("warning %t %+v", shown, warning)
			}
		})
	}
}

// hubClient is a host on another process whose events the test sends.
type hubClient struct {
	*ownerClient
	hub *control.Hub
}

func (c hubClient) Subscribe(ctx context.Context, at control.Cursor) (control.Subscription, error) {
	return c.hub.Subscribe(ctx, at)
}

// A terminal attached to a separate host warns about the machine from what that
// host measures, and stops when it has cooled.
func TestMachineWarningInAnAttachedTerminal(t *testing.T) {
	window, client := attachedWindows(t).open(true)
	remote := hubClient{client, control.NewHub("separate", 8)}
	window.executionClient = remote
	window.startHostWatch(t.Context())
	if h := window.hostWatch.Load(); h == nil || h.sampler != nil {
		t.Fatal("the attached terminal measures the machine itself")
	}
	window.watchExecutionClient(remote)
	at := time.Now()
	publish := func(hot bool) {
		at = at.Add(time.Second)
		remote.hub.PublishObservation(control.Observation{Host: &control.HostObservation{
			Sample: hostwatch.Sample{At: at, CPUPackageTempC: 91, CPUPackageTempCKnown: true},
			State:  hostwatch.State{ActiveRules: map[string]bool{ruleThermal: hot}},
		}})
	}
	board := vm.Board{Top: vm.TopBar{WorkMode: string(marshal.WorkModeManual)}}
	shown := func() string {
		a := consoleAttention{w: window}
		a.render(console.ThreadView{Cols: 80, Rows: 20, Plain: true}, true, board)
		return strings.Join(a.warning, "\n")
	}
	if got := shown(); got != "" {
		t.Fatalf("a warning before the host has measured anything: %q", got)
	}
	for _, hot := range []bool{true, false} {
		// Sent again until it is taken: the terminal may not listen yet.
		chatWaitFor(t, "the warning to follow the host", func() bool {
			publish(hot)
			time.Sleep(5 * time.Millisecond)
			return strings.Contains(shown(), "The machine is hot · CPU at 91 °C") == hot
		})
	}
}

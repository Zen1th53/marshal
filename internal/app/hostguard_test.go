package app

import (
	"context"
	"encoding/json"
	"os"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/Zen1th53/marshal/internal/app/control"
	"github.com/Zen1th53/marshal/internal/hostwatch"
	"github.com/Zen1th53/marshal/internal/marshal"
	"github.com/Zen1th53/marshal/internal/settingscatalog"
	"github.com/Zen1th53/marshal/internal/workerlaunch"
)

// hostReading is one second of a synthetic machine: a calm 28-thread one with
// 62 GiB unless a case changes a field.
type hostReading struct {
	temp, load, busy float64
	availGiB         uint64
	noTemp, noCPU    bool
}

func calmReading() hostReading { return hostReading{temp: 55, load: 3, busy: 10, availGiB: 40} }

// hostTrace replays readings one second apart.
type hostTrace struct {
	at          time.Time
	total, idle uint64
	now         hostReading
}

func (h *hostTrace) Read(context.Context) (hostwatch.Sample, error) {
	h.at = h.at.Add(time.Second)
	h.total += 2800
	h.idle += uint64(2800 * (100 - h.now.busy) / 100)
	return hostwatch.Sample{
		At:              h.at,
		CPUPackageTempC: h.now.temp, CPUPackageTempCKnown: !h.now.noTemp,
		CPUThreads: 28, CPULoadAvg1: h.now.load, CPULoadAvgKnown: !h.now.noCPU,
		CPUTicksTotal: h.total, CPUTicksIdle: h.idle, CPUTicksKnown: true,
		MemTotalBytes: 62 << 30, MemTotalBytesKnown: true, MemAvailableBytes: h.now.availGiB << 30, MemAvailableBytesKnown: true,
	}, nil
}

func tracedPolling(t *testing.T) (*PollingService, func(hostReading, int)) {
	t.Helper()
	trace := &hostTrace{at: time.Date(2026, 12, 20, 9, 0, 0, 0, time.UTC)}
	s := NewPollingServiceWithOptions(PollingOptions{Host: trace})
	return s, func(r hostReading, seconds int) {
		trace.now = r
		for range seconds {
			s.pollHost(t.Context())
		}
	}
}

func guardRules(s HostGuardState) string {
	var rules []string
	for _, w := range s.Warnings {
		rules = append(rules, w.Rule)
	}
	return strings.Join(rules, "+")
}

func TestHostGuardSyntheticCases(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	with := func(change func(*hostReading)) hostReading {
		r := calmReading()
		change(&r)
		return r
	}
	for _, tc := range []struct {
		name    string
		reading hostReading
		seconds int
		rules   string
		cap     int
		text    string
	}{
		{"calm", calmReading(), 60, "", 12, ""},
		{"hot", with(func(r *hostReading) { r.temp = 96 }), 35, hostRuleHot, 6, "CPU at 96 °C"},
		{"busy", with(func(r *hostReading) { r.load, r.busy = 42, 97 }), 45, HostRuleBusy, 12, "load 42.0 on 28 CPU threads"},
		{"busy for a moment", with(func(r *hostReading) { r.load, r.busy = 42, 97 }), 20, "", 12, ""},
		{"high load, idle processor", with(func(r *hostReading) { r.load, r.busy = 42, 20 }), 60, "", 12, ""},
		{"low memory", with(func(r *hostReading) { r.availGiB = 3 }), 5, hostRuleLowMemory, 12, "3 GB of 66 GB memory free"},
		{"all three", hostReading{temp: 96, load: 42, busy: 97, availGiB: 3}, 45, hostRuleHot + "+" + hostRuleLowMemory + "+" + HostRuleBusy, 6, "CPU at 96 °C"},
		{"unknown", hostReading{temp: 96, load: 42, busy: 97, availGiB: 40, noTemp: true, noCPU: true}, 60, "", 12, ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s, play := tracedPolling(t)
			// Unknown has no earlier reading either, like a computer that
			// offers none.
			if !tc.reading.noTemp {
				play(calmReading(), 40)
			}
			play(tc.reading, tc.seconds)
			got := s.HostGuard()
			if guardRules(got) != tc.rules || got.Hot != strings.Contains(tc.rules, hostRuleHot) {
				t.Fatalf("guard %+v, want rules %q", got, tc.rules)
			}
			if n := s.HostLaneCap(12); n != tc.cap {
				t.Fatalf("worker starts capped at %d, want %d", n, tc.cap)
			}
			for _, w := range got.Warnings {
				if w.Reason == "" || w.Reading == "" || w.Suggestion == "" {
					t.Fatalf("incomplete warning %+v", w)
				}
			}
			if tc.text != "" && got.Warnings[0].Reading != tc.text {
				t.Fatalf("reading %q, want %q", got.Warnings[0].Reading, tc.text)
			}
			play(calmReading(), 90)
			if got := s.HostGuard(); got.Hot || len(got.Warnings) != 0 || s.HostLaneCap(12) != 12 {
				t.Fatalf("a calm machine keeps %+v", got)
			}
		})
	}
	if HotWorkerCap(3) != 2 || HotWorkerCap(2) != 2 || HotWorkerCap(1) != 1 || HotWorkerCap(0) != 0 {
		t.Fatal("a hot machine must keep at least two workers and never raise the number")
	}
}

// Missing CPU readings change nothing for a moment and then end the warning.
func TestHostGuardBusyNeedsReadings(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	s, play := tracedPolling(t)
	busy := calmReading()
	busy.load, busy.busy = 42, 97
	play(busy, 45)
	busy.noCPU = true
	play(busy, 5)
	if got := s.HostGuard(); guardRules(got) != HostRuleBusy || !strings.Contains(got.Warnings[0].Reading, "cannot be read") {
		t.Fatalf("a short gap: %+v", got)
	}
	play(busy, 10)
	if got := s.HostGuard(); len(got.Warnings) != 0 {
		t.Fatalf("an unknown load still warns: %+v", got)
	}
}

// A client that attaches after the edges, also from another process, derives
// the state the runtime has.
func TestHostGuardIsOneStateForEveryClient(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	s, play := tracedPolling(t)
	s.hostEvents = control.NewHub("host", 4)
	play(hostReading{temp: 96, load: 42, busy: 97, availGiB: 3}, 60)
	want := s.HostGuard()
	if len(want.Warnings) != 3 {
		t.Fatalf("runtime state %+v", want)
	}
	for name, hub := range map[string]*control.Hub{"same process": s.hub, "host": s.hostEvents} {
		latest, ok := hub.LatestObservation()
		if !ok || latest.Host == nil {
			t.Fatalf("%s: nothing published", name)
		}
		if len(latest.Host.Actions) != 0 {
			t.Fatalf("%s: this reading must carry no edge: %+v", name, latest.Host.Actions)
		}
		data, err := json.Marshal(latest.Host)
		if err != nil {
			t.Fatal(err)
		}
		var remote control.HostObservation
		if err := json.Unmarshal(data, &remote); err != nil {
			t.Fatal(err)
		}
		if got := HostGuardStateOf(remote); !reflect.DeepEqual(got, want) {
			t.Fatalf("%s sees %+v, the runtime has %+v", name, got, want)
		}
	}
}

func TestHostGuardEndsWithItsReadings(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	hot := calmReading()
	hot.temp = 96
	s := NewPollingServiceWithOptions(PollingOptions{Host: &hostTrace{at: time.Now(), now: hot}, HostEvery: time.Millisecond})
	s.Start(t.Context())
	defer s.Stop()
	for deadline := time.Now().Add(10 * time.Second); s.HostLaneCap(12) != 6; time.Sleep(time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatal("nobody watched and the hot machine lowered nothing")
		}
	}
	s.Stop()
	if got := s.HostGuard(); got.Hot || s.HostLaneCap(12) != 12 {
		t.Fatalf("the limit outlived its readings: %+v", got)
	}
	var none *PollingService
	quotaOnly := NewPollingServiceWithOptions(PollingOptions{})
	if none.HostLaneCap(12) != 12 || none.HostGuard().Hot || quotaOnly.HostLaneCap(12) != 12 || quotaOnly.HostGuard().Hot {
		t.Fatal("a service without host readings lowered something")
	}
}

// A project and a user who already saved their values keep them: the guard
// follows the saved thresholds, lowers starts in memory and writes nothing.
func TestHostGuardKeepsSavedValues(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	root := diffTestRepo(t)
	if _, err := Bootstrap(t.Context(), root); err != nil {
		t.Fatal(err)
	}
	runtime, err := Open(t.Context(), root)
	if err != nil {
		t.Fatal(err)
	}
	defer runtime.Close()
	service := runtime.Marshal()
	record, err := service.Store.GetMarshalSettings(t.Context(), service.ProjectID)
	if err != nil {
		t.Fatal(err)
	}
	saved, err := settingscatalog.Apply(record.Value, "global-cap", "8")
	if err != nil {
		// The governed edition has a fixed worker cap.
		if saved, err = settingscatalog.Apply(record.Value, "rework-limit", "1"); err != nil {
			t.Fatal(err)
		}
	}
	revision, _, err := service.Store.CommitMarshalSettings(t.Context(), service.ProjectID, saved, record.Revision, "owner")
	if err != nil {
		t.Fatal(err)
	}
	path, err := settingscatalog.PreferencesPath()
	if err != nil {
		t.Fatal(err)
	}
	set := func(key, value string) {
		t.Helper()
		p, err := settingscatalog.ReadPreferences(path)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := settingscatalog.ApplyPreference(path, key, value, "owner", p.Revision); err != nil {
			t.Fatalf("%s: %v", key, err)
		}
	}
	set("thermal-release", "60")
	set("thermal-trigger", "70")

	s, play := tracedPolling(t)
	service.LaneCap = s.HostLaneCap
	_, configured := marshal.EffectiveWorkerLimits(saved)
	run := marshal.Run{Settings: saved}
	next := marshal.Task{PlanTaskID: "next", Worker: "codex"}
	var running []MarshalDispatch
	for i := range configured / 2 {
		running = append(running, MarshalDispatch{TaskID: "running-" + string(rune('a'+i))})
	}
	admitted := func() DispatchAdmission {
		adm, _, _ := service.recoveryAdmission(t.Context(), run, next, running, time.Now())
		return adm
	}
	play(calmReading(), 40)
	if adm := admitted(); !adm.Allowed {
		t.Fatalf("a cool machine holds a start: %+v", adm)
	}
	warm := calmReading()
	warm.temp = 75 // above the saved threshold, below the default one
	play(warm, 40)
	if adm := admitted(); adm.Allowed || adm.Code != AdmissionCapacity || adm.EffectiveCap != configured/2 {
		t.Fatalf("the saved threshold was not used: %+v", adm)
	}
	play(calmReading(), 40)
	if adm := admitted(); !adm.Allowed {
		t.Fatalf("still held after cooling: %+v", adm)
	}
	after, err := service.Store.GetMarshalSettings(t.Context(), service.ProjectID)
	_, still := marshal.EffectiveWorkerLimits(after.Value)
	if err != nil || after.Revision != revision || still != configured {
		t.Fatalf("the guard changed saved settings: %+v %v", after, err)
	}

	set("thermal-enabled", "off")
	s, play = tracedPolling(t)
	warm.temp = 99
	play(warm, 40)
	if s.HostGuard().Hot || s.HostLaneCap(12) != 12 {
		t.Fatal("the guard ran although the user turned it off")
	}
}

type hostGuardTestBoard struct{ done chan struct{} }

func (hostGuardTestBoard) Link() (string, error) { return "", nil }
func (hostGuardTestBoard) LinkReused() bool      { return false }
func (hostGuardTestBoard) CommandFailure(*CommandFailureUpdate) CommandFailureState {
	return CommandFailureState{}
}
func (b hostGuardTestBoard) Done() <-chan struct{} { return b.done }
func (hostGuardTestBoard) Close()                  {}

// `marshal serve` with no Board work and no client reads the machine itself.
func TestServeHostReadsTheMachineWithoutClients(t *testing.T) {
	// A short home keeps the socket paths below the system's limit.
	home, err := os.MkdirTemp("", "hg-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(home) })
	t.Setenv("HOME", home)
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	t.Setenv("MARSHAL_NO_USAGE_PROBES", "1")
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	read := false
	wait := func(ctx context.Context) error { <-ctx.Done(); return nil }
	err = ServeHost(ctx, diffTestRepo(t), HostAdapters{
		StartBoard: func(_ context.Context, r *Runtime, host *ExecutionHost) (HostBoard, error) {
			defer cancel()
			service := r.pollingService.Load()
			if !service.PublishesHost() {
				t.Error("the host does not read the machine")
				return hostGuardTestBoard{make(chan struct{})}, nil
			}
			for deadline := time.Now().Add(15 * time.Second); time.Now().Before(deadline) && !read; time.Sleep(5 * time.Millisecond) {
				latest, ok := host.hub.LatestObservation()
				read = ok && latest.Host != nil && !latest.Host.Sample.At.IsZero()
			}
			return hostGuardTestBoard{make(chan struct{})}, nil
		},
		ServeRuntime: func(ctx context.Context, _ *Runtime, _ string) error { return wait(ctx) },
		ServeOperator: func(ctx context.Context, _ *Runtime, _ *ExecutionHost, _ *workerlaunch.Credential, _ HostBoard, _ string) error {
			return wait(ctx)
		},
	})
	if err != nil || !read {
		t.Fatalf("machine read %v, serve %v", read, err)
	}
}

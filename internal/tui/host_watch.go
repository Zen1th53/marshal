package tui

import (
	"context"
	"fmt"
	"maps"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/Zen1th53/marshal/internal/app"
	"github.com/Zen1th53/marshal/internal/app/control"
	"github.com/Zen1th53/marshal/internal/hostwatch"
	"github.com/Zen1th53/marshal/internal/settingscatalog"
)

// The host watcher follows samples as long as the TUI runs. A standalone
// workspace samples locally. The GPU probe runs at most every hostGPUEvery.
// The go build cache is measured off the sampling path, only when the Host
// view opens (hostwatch.GoCacheGauge), never on a timer.
const (
	hostSampleEvery = time.Second
	hostRingSize    = 120
	hostLogMax      = 50
	hostGPUEvery    = time.Minute
	hostFactsEvery  = time.Minute
	// hostPolicyWindow is the window the policy is evaluated over. The
	// thermal rule averages its last 30 s and the throttle rule turns the
	// window's counter delta into a rate per minute.
	hostPolicyWindow = time.Minute
)

// Rule names as hostwatch.Policy reports them.
const (
	ruleThermal  = "thermal_package_temp"
	ruleDisk     = "disk_free_low"
	ruleMemory   = "memory_available_low"
	ruleThrottle = "cpu_throttle_rate_high"
	ruleGPU      = "gpu_temp_high"
	ruleNVMe     = "nvme_temp_high"
)

// hostSampler is what the watcher reads the host through; tests give it a
// fake.
type hostSampler interface {
	Read(context.Context) (hostwatch.Sample, error)
}

// hostLogEntry is one line of the HOST LOG: what the watcher noticed or did.
type hostLogEntry struct {
	At   time.Time
	Kind string // thermal, disk, memory, throttle, gpu, nvme, info
	Msg  string
}

// hostWatcher owns the ring of samples, the policy state and the HOST LOG.
type hostWatcher struct {
	sampler   hostSampler
	policy    hostwatch.Policy
	ring      *hostwatch.Ring
	every     time.Duration
	now       func() time.Time
	facts     func() hostFacts                                    // nil: no slow facts
	cacheSize func(context.Context) (hostwatch.GoCacheSize, bool) // nil: not measured
	viewOpen  func() bool                                         // whether the Host view is shown; nil: never
	goCache   hostwatch.GoCacheGauge
	guard     *hostLaneGuard        // nil: no lane-cap action
	changed   func(keyChanged bool) // after each sample; may be nil

	mu      sync.Mutex
	state   hostwatch.State
	log     []hostLogEntry // newest first
	notices map[string]string
	hf      hostFacts
	factsAt time.Time
	net     struct {
		day      string
		iface    string
		rx, tx   uint64 // counters at the start of the day's baseline
		since    time.Time
		baseline bool
	}
	key                 string
	wg                  sync.WaitGroup
	done                chan struct{}
	observedAt          time.Time
	thermalRepairNotice string
}

func newHostWatcher(s hostSampler) *hostWatcher {
	return &hostWatcher{
		sampler: s,
		policy:  userHostPolicy(),
		ring:    hostwatch.NewRing(hostRingSize),
		every:   hostSampleEvery,
		now:     time.Now,
		notices: map[string]string{},
		done:    make(chan struct{}),
	}
}

// run samples every h.every until ctx ends, then waits for a cache
// measurement still in flight and closes done.
func (h *hostWatcher) run(ctx context.Context) {
	defer close(h.done)
	defer h.wg.Wait()
	if h.guard != nil {
		// A thermal cap never outlives the watcher that applied it.
		defer h.guard.stop()
	}
	h.addLog("info", fmt.Sprintf("watching every %s · GPU every %s · policy below", shortDur(h.every), shortDur(hostGPUEvery)))
	t := time.NewTicker(h.every)
	defer t.Stop()
	for {
		h.step(ctx)
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
	}
}

// step takes one sample, evaluates the policy over the last minute and acts
// on its edges.
func (h *hostWatcher) step(ctx context.Context) {
	if ctx.Err() != nil {
		return
	}
	s, err := h.sampler.Read(ctx)
	if err != nil {
		return
	}
	if s.At.IsZero() {
		s.At = h.now()
	}
	h.ring.Push(s)
	h.refreshSlow(ctx, s.At)
	h.noteNet(s)
	window := h.window()
	h.mu.Lock()
	prev := h.state
	h.mu.Unlock()
	next, actions := h.policy.Evaluate(window, prev)
	h.mu.Lock()
	h.state = next
	h.mu.Unlock()
	for _, a := range actions {
		h.act(a, window)
	}
	h.guard.flush()
	key := h.snapshot().vitalsKey()
	h.mu.Lock()
	changed := key != h.key
	h.key = key
	h.mu.Unlock()
	if h.changed != nil {
		h.changed(changed)
	}
}

// observe applies an app-owned host sample and its already-evaluated policy
// edges to the TUI projection. It does not sample hardware or evaluate policy.
func (h *hostWatcher) observe(ctx context.Context, observation hostwatch.Sample, state hostwatch.State, actions []hostwatch.Action, reconcile bool) {
	h.mu.Lock()
	if !h.observedAt.IsZero() && !observation.At.After(h.observedAt) {
		h.mu.Unlock()
		return
	}
	h.observedAt = observation.At
	h.mu.Unlock()
	h.ring.Push(observation)
	h.refreshSlow(ctx, observation.At)
	h.noteNet(observation)
	h.mu.Lock()
	h.state = hostwatch.State{ActiveRules: make(map[string]bool, len(state.ActiveRules))}
	for key, active := range state.ActiveRules {
		h.state.ActiveRules[key] = active
	}
	h.mu.Unlock()
	window := h.window()
	for _, action := range actions {
		if !reconcile || action.Rule != ruleThermal {
			h.act(action, window)
		}
	}
	if reconcile && h.guard != nil {
		active := state.ActiveRules[ruleThermal]
		if active != h.guard.view().Active {
			kind := hostwatch.ActionRelease
			if active {
				kind = hostwatch.ActionTrigger
			}
			h.act(hostwatch.Action{Rule: ruleThermal, Kind: kind}, window)
		}
	}
	h.guard.flush()
	key := h.snapshot().vitalsKey()
	h.mu.Lock()
	changed := key != h.key
	h.key = key
	h.mu.Unlock()
	if h.changed != nil {
		h.changed(changed)
	}
}

// observation is the last reading with the rules it broke. A reading that is no
// longer renewed says nothing about the machine now.
func (h *hostWatcher) observation() control.HostObservation {
	all := h.ring.Samples()
	if len(all) == 0 || h.now().Sub(all[len(all)-1].At) > hostPolicyWindow {
		return control.HostObservation{}
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	return control.HostObservation{Sample: all[len(all)-1], State: hostwatch.State{ActiveRules: maps.Clone(h.state.ActiveRules)}}
}

// window is the samples of the last hostPolicyWindow, oldest first.
func (h *hostWatcher) window() []hostwatch.Sample {
	all := h.ring.Samples()
	if len(all) == 0 {
		return nil
	}
	cut := all[len(all)-1].At.Add(-hostPolicyWindow)
	i := 0
	for i < len(all)-1 && all[i].At.Before(cut) {
		i++
	}
	return all[i:]
}

// act records one edge of the policy in the HOST LOG and, for the rules
// that have one, takes their action or raises their notice.
func (h *hostWatcher) act(a hostwatch.Action, window []hostwatch.Sample) {
	trigger := a.Kind == hostwatch.ActionTrigger
	switch a.Rule {
	case ruleThermal:
		avg, _ := avgPackage(window, h.policy.ThermalWindow())
		var msg, outcome string
		if trigger {
			msg = fmt.Sprintf("GUARD · package %d s avg %.1f °C > %s", int(h.policy.ThermalWindow()/time.Second), avg, trimFloat(h.policy.PackageTempTriggerC))
			if h.guard != nil {
				outcome = h.guard.trigger(avg)
			}
		} else {
			msg = fmt.Sprintf("RELEASE · package %d s avg %.1f °C < %s", int(h.policy.ThermalWindow()/time.Second), avg, trimFloat(h.policy.PackageTempReleaseC))
			if h.guard != nil {
				outcome = h.guard.release()
			}
		}
		if outcome != "" {
			msg += " → " + outcome
		}
		h.addLog("thermal", msg)
		if trigger {
			h.setNotice(a.Rule, "host: thermal guard · "+firstNonEmpty(outcome, msg))
		} else {
			h.setNotice(a.Rule, "")
		}
	case ruleDisk:
		h.addLog("disk", a.Reason)
		if trigger {
			h.setNotice(a.Rule, "Disk almost full: "+hostwatch.GBText(a.FreeBytes)+" left. Marshal keeps running.")
		} else {
			h.setNotice(a.Rule, "")
		}
	case ruleMemory:
		h.addLog("memory", degrees(a.Reason)+noticeSuffix(trigger))
		if trigger {
			h.setNotice(a.Rule, "host: "+degrees(a.Reason)+". No automatic action.")
		} else {
			h.setNotice(a.Rule, "")
		}
	default:
		h.addLog(ruleKind(a.Rule), degrees(a.Reason))
	}
}

// thermalRepairRule keys the notice about a lane cap an earlier session
// may have saved for the thermal guard.
const thermalRepairRule = "thermal_cap_repair"

func (h *hostWatcher) noteThermalRepair(msg string) {
	if msg == "" {
		return
	}
	h.mu.Lock()
	if h.thermalRepairNotice == msg {
		h.mu.Unlock()
		return
	}
	h.thermalRepairNotice = msg
	h.mu.Unlock()
	h.addLog("thermal", msg)
	if strings.HasPrefix(msg, "global-cap ") {
		h.setNotice(thermalRepairRule, "host: "+msg)
	}
}

func noticeSuffix(trigger bool) string {
	if trigger {
		return " → notice only, no automatic action"
	}
	return ""
}

func ruleKind(rule string) string {
	switch rule {
	case ruleThermal:
		return "thermal"
	case ruleDisk:
		return "disk"
	case ruleMemory:
		return "memory"
	case ruleThrottle:
		return "throttle"
	case ruleGPU:
		return "gpu"
	case ruleNVMe:
		return "nvme"
	}
	return "info"
}

// degrees writes the policy's plain " C" unit as °C.
func degrees(s string) string {
	s = strings.ReplaceAll(s, " C ", " °C ")
	if strings.HasSuffix(s, " C") {
		s = strings.TrimSuffix(s, " C") + " °C"
	}
	return s
}

func (h *hostWatcher) addLog(kind, msg string) {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.log = append([]hostLogEntry{{At: h.now(), Kind: kind, Msg: msg}}, h.log...)
	if len(h.log) > hostLogMax {
		h.log = h.log[:hostLogMax]
	}
}

func (h *hostWatcher) setNotice(rule, text string) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if text == "" {
		delete(h.notices, rule)
		return
	}
	h.notices[rule] = text
}

// refreshSlow re-reads the host facts once a minute. It measures the go
// build cache in the background only when the Host view has just opened
// (at most every hostwatch.GoCacheEvery); the periodic sample never does.
func (h *hostWatcher) refreshSlow(ctx context.Context, at time.Time) {
	h.mu.Lock()
	factsDue := h.facts != nil && (h.factsAt.IsZero() || at.Sub(h.factsAt) >= hostFactsEvery)
	if factsDue {
		h.factsAt = at
	}
	h.mu.Unlock()
	cacheDue := h.cacheSize != nil && h.goCache.Observe(h.viewOpen != nil && h.viewOpen(), at)
	if factsDue {
		f := h.facts()
		h.mu.Lock()
		h.hf = f
		h.mu.Unlock()
	}
	if cacheDue {
		h.wg.Add(1)
		go func() {
			defer h.wg.Done()
			h.goCache.Finish(h.cacheSize(ctx))
		}()
	}
}

// noteNet keeps the counters at the start of today, or at the watcher's
// first sample when it started later, so the view can show today's traffic.
func (h *hostWatcher) noteNet(s hostwatch.Sample) {
	if !s.NetRxBytesKnown || !s.NetTxBytesKnown {
		return
	}
	day := s.At.Format("2006-01-02")
	h.mu.Lock()
	defer h.mu.Unlock()
	if !h.net.baseline || h.net.day != day || h.net.iface != s.NetInterface || s.NetRxBytes < h.net.rx || s.NetTxBytes < h.net.tx {
		h.net.day, h.net.rx, h.net.tx, h.net.since, h.net.baseline = day, s.NetRxBytes, s.NetTxBytes, s.At, true
		h.net.iface = s.NetInterface
	}
}

// hostSnapshot is everything the chip and the Host view paint, copied so
// painting holds no lock.
type hostSnapshot struct {
	Now     time.Time
	Every   time.Duration
	Samples []hostwatch.Sample // oldest first
	Active  map[string]bool
	Policy  hostwatch.Policy
	Log     []hostLogEntry // newest first
	Notice  string
	Facts   hostFacts
	GoCache struct {
		hostwatch.GoCacheSize
		Known bool
	}
	Net struct {
		Since  time.Time
		Rx, Tx uint64
		Known  bool
	}
	Guard hostGuardView
}

func (h *hostWatcher) snapshot() hostSnapshot {
	var s hostSnapshot
	s.Samples = h.ring.Samples()
	h.mu.Lock()
	defer h.mu.Unlock()
	s.Now = h.now()
	s.Every = h.every
	s.Policy = h.policy
	s.Active = map[string]bool{}
	for k, v := range h.state.ActiveRules {
		s.Active[k] = v
	}
	s.Log = append([]hostLogEntry(nil), h.log...)
	for _, rule := range []string{ruleThermal, ruleDisk, ruleMemory, thermalRepairRule} {
		if n := h.notices[rule]; n != "" {
			s.Notice = n
			break
		}
	}
	s.Facts = h.hf
	s.GoCache.GoCacheSize, s.GoCache.Known = h.goCache.Size()
	if h.guard != nil {
		s.Guard = h.guard.view()
	}
	if last, ok := s.latest(); ok && h.net.baseline && last.NetInterface == h.net.iface &&
		last.NetRxBytesKnown && last.NetTxBytesKnown && last.NetRxBytes >= h.net.rx && last.NetTxBytes >= h.net.tx {
		s.Net.Since, s.Net.Rx, s.Net.Tx, s.Net.Known = h.net.since, last.NetRxBytes-h.net.rx, last.NetTxBytes-h.net.tx, true
	}
	return s
}

func (s hostSnapshot) latest() (hostwatch.Sample, bool) {
	if len(s.Samples) == 0 {
		return hostwatch.Sample{}, false
	}
	return s.Samples[len(s.Samples)-1], true
}

// avgPackage averages the package temperature over the last d of window.
func avgPackage(window []hostwatch.Sample, d time.Duration) (float64, bool) {
	if len(window) == 0 {
		return 0, false
	}
	cut := window[len(window)-1].At.Add(-d)
	var sum float64
	var n int
	for _, s := range window {
		if !s.At.Before(cut) && s.CPUPackageTempCKnown {
			sum += s.CPUPackageTempC
			n++
		}
	}
	if n == 0 {
		return 0, false
	}
	return sum / float64(n), true
}

// root is the primary storage volume of the latest sample.
func (s hostSnapshot) root() (hostwatch.DiskMountUsage, bool) {
	last, ok := s.latest()
	if !ok {
		return hostwatch.DiskMountUsage{}, false
	}
	for _, m := range last.DiskMounts {
		if (m.MountPoint == "/" || m.MountPoint == hostwatch.DarwinDataVolume) && m.Known && m.TotalBytes > 0 {
			return m, true
		}
	}
	return hostwatch.DiskMountUsage{}, false
}

// throttleRate is package throttle events per minute over the last minute.
func (s hostSnapshot) throttleRate() (float64, bool) {
	return s.rate(func(x hostwatch.Sample) (uint64, bool) {
		return uint64(max(0, x.CPUPackageThrottleCount)), x.CPUPackageThrottleKnown
	}, 60)
}

// cpuBusy is the percent of CPU time not idle between the latest sample
// and the preceding sample with ticks.
func (s hostSnapshot) cpuBusy() (pct float64, ok bool) {
	b, ok := s.latest()
	if !ok || !b.CPUTicksKnown {
		return 0, false
	}
	for i := len(s.Samples) - 2; i >= 0; i-- {
		a := s.Samples[i]
		if !a.CPUTicksKnown {
			continue
		}
		if b.CPUTicksTotal <= a.CPUTicksTotal || b.CPUTicksIdle < a.CPUTicksIdle {
			return 0, false
		}
		dt := b.CPUTicksTotal - a.CPUTicksTotal
		di := b.CPUTicksIdle - a.CPUTicksIdle
		if di > dt {
			return 0, false
		}
		return 100 * float64(dt-di) / float64(dt), true
	}
	return 0, false
}

func (s hostSnapshot) memorySample() (hostwatch.Sample, bool) {
	last, ok := s.latest()
	return last, ok && last.MemTotalBytesKnown && last.MemAvailableBytesKnown &&
		last.MemTotalBytes > 0 && last.MemAvailableBytes <= last.MemTotalBytes
}

// rate is the per-second (scale 1) or per-minute (scale 60) rate of a
// counter over the last minute of samples.
func (s hostSnapshot) rate(get func(hostwatch.Sample) (uint64, bool), scale float64) (float64, bool) {
	last, ok := s.latest()
	if !ok {
		return 0, false
	}
	lv, lok := get(last)
	if !lok {
		return 0, false
	}
	cut := last.At.Add(-hostPolicyWindow)
	for _, x := range s.Samples {
		if x.At.Before(cut) {
			continue
		}
		v, ok := get(x)
		secs := last.At.Sub(x.At).Seconds()
		if !ok || secs <= 0 {
			continue
		}
		if lv < v {
			return 0, true
		}
		return float64(lv-v) / secs * scale, true
	}
	return 0, false
}

func firstNonEmpty(s ...string) string {
	for _, x := range s {
		if x != "" {
			return x
		}
	}
	return ""
}

func trimFloat(f float64) string {
	return strings.TrimSuffix(strings.TrimRight(fmt.Sprintf("%.1f", f), "0"), ".")
}

func shortDur(d time.Duration) string {
	if d%time.Second == 0 {
		return fmt.Sprintf("%d s", int(d/time.Second))
	}
	return d.String()
}

// startHostWatch starts the screen's host watcher on the live host. It
// follows the runtime's samples over its in-process or detached connection.
// A standalone workspace handles sampling and thermal repair locally.
func (w *Workspace) startHostWatch(ctx context.Context) {
	remoteHost := w.executionClient != nil && w.executionHost == nil
	h := newHostWatcher(nil)
	h.facts = func() hostFacts { return readHostFacts(liveHostRoots, time.Now()) }
	h.cacheSize = func(ctx context.Context) (hostwatch.GoCacheSize, bool) {
		return hostwatch.MeasureGoCache(ctx, hostwatch.GoBuildCacheDir(), hostwatch.GoCacheFileBudget)
	}
	h.viewOpen = func() bool { return w.hostView.Load() && w.screenShown() }
	localHost := w.polling.PublishesHost()
	if localHost || remoteHost {
		w.configureHostWatcher(h)
		w.hostWatch.Store(h)
		if localHost {
			if latest, ok := w.polling.Latest(); ok && latest.Host != nil {
				h.noteThermalRepair(latest.Host.ThermalNotice)
				if !latest.Host.Sample.At.IsZero() {
					h.observe(ctx, latest.Host.Sample, latest.Host.State, latest.Host.Actions, true)
				}
			}
		}
		return
	}
	sampler := hostwatch.NewSampler()
	sampler.GPUEvery = hostGPUEvery
	sampler.NetInterface = defaultRouteIface(liveHostRoots.Proc + "/net/route")
	h.sampler = sampler
	w.startHostWatchWith(ctx, h)
}

// startHostWatchWith runs h as workspace background work, so Close stops
// it with the rest. The lane guard acts through this workspace's inbox.
func (w *Workspace) startHostWatchWith(ctx context.Context, h *hostWatcher) bool {
	w.configureHostWatcher(h)
	w.hostWatch.Store(h)
	return w.startBackground(ctx, func(ctx context.Context) {
		h.noteThermalRepair(w.repairThermalCap(ctx))
		h.run(ctx)
	})
}

func (w *Workspace) configureHostWatcher(h *hostWatcher) {
	if h.guard == nil {
		h.guard = &hostLaneGuard{sink: workspaceLaneCapSink{w}}
	}
	var warned atomic.Value
	h.changed = func(keyChanged bool) {
		// The Console shows the warning itself, wherever the figures are, and
		// the figures leave out some of its rules.
		warning := ""
		if active := app.HostGuardStateOf(h.observation()).Warnings; len(active) > 0 {
			warning = active[0].Reason + active[0].Reading
		}
		if before, _ := warned.Swap(warning).(string); before != warning && w.screenShown() {
			w.requestRepaint()
		}
		// The vitals row sits on every screen, so a changed figure repaints
		// whenever a screen is up; the Host view repaints for every sample.
		if keyChanged && !w.vitalsInStatus() {
			w.vitalsDirty.Store(true)
		}
		if w.hostView.Load() && w.screenShown() {
			w.requestRepaint()
		}
	}
}

func userHostPolicy() hostwatch.Policy {
	p := hostwatch.DefaultPolicy()
	p.PackageTempTriggerC, _ = strconv.ParseFloat(settingscatalog.UserPreference("thermal-trigger"), 64)
	p.PackageTempReleaseC, _ = strconv.ParseFloat(settingscatalog.UserPreference("thermal-release"), 64)
	p.PackageTempWindowSeconds, _ = strconv.Atoi(settingscatalog.UserPreference("thermal-window"))
	p.ThermalDisabled = settingscatalog.UserPreference("thermal-enabled") == "off"
	return validHostPolicy(p)
}

// validHostPolicy keeps the default thermal thresholds when the saved ones
// are unusable: release must be below trigger and the window positive.
func validHostPolicy(p hostwatch.Policy) hostwatch.Policy {
	d := hostwatch.DefaultPolicy()
	if p.PackageTempTriggerC <= 0 || p.PackageTempReleaseC <= 0 || p.PackageTempReleaseC >= p.PackageTempTriggerC {
		p.PackageTempTriggerC, p.PackageTempReleaseC = d.PackageTempTriggerC, d.PackageTempReleaseC
	}
	if p.PackageTempWindowSeconds <= 0 || p.PackageTempWindowSeconds > 60 {
		p.PackageTempWindowSeconds = d.PackageTempWindowSeconds
	}
	return p
}

package app

import (
	"cmp"
	"context"
	"errors"
	"log/slog"
	"maps"
	"math"
	"os"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	providerspec "github.com/Zen1th53/marshal/internal/adapter/provider"
	"github.com/Zen1th53/marshal/internal/adapter/providers"
	"github.com/Zen1th53/marshal/internal/autolayer/decide"
	"github.com/Zen1th53/marshal/internal/hostwatch"
	"github.com/Zen1th53/marshal/internal/marshal"
	"github.com/Zen1th53/marshal/internal/model"
	"github.com/Zen1th53/marshal/internal/project"
	"github.com/Zen1th53/marshal/internal/settingscatalog"
	"github.com/Zen1th53/marshal/internal/store"
	"github.com/Zen1th53/marshal/internal/usage"
)

// The settings observer writes down what Marshal would choose for every setting
// that it may choose, and why. It only watches: it changes no setting, start, provider,
// model or account, in Auto or in Manual, and nothing reads its records to act.
//
// Its facts are those this process already holds. It runs no provider CLI, asks
// for no model list, checks no sign-in and marks nothing as paused, so a fact
// that nobody has read yet is unknown.

const (
	settingsObserveEvery = 30 * time.Second
	// settingsObserveTimeout bounds one look, so that a busy store cannot hold it.
	settingsObserveTimeout = 10 * time.Second
	// machineReadingsWait is how long a gap in the machine's readings, as after a
	// start or a sleeping computer, is waited out before it is written down.
	machineReadingsWait = 3 * time.Minute
	// modelListMaxAge is long on purpose: what an installed CLI offers changes
	// with its version, and nothing here may ask it again.
	modelListMaxAge = 24 * time.Hour
	// settingIntentsEvery rereads whose the settings are although no setting
	// changed: an answer of the owner leaves the settings revision as it is.
	settingIntentsEvery = 10 * time.Minute
	// silencesEvery rereads the measured workers, which change slowly.
	silencesEvery = 10 * time.Minute
	// sensorsMaxAge is well above the time between two sensor readings.
	sensorsMaxAge = 3 * hostwatch.SensorsEvery

	// launchPin marks a value that the launch environment sets.
	launchPin = "launch-environment"

	// lostWritesInput is on every record: how many decisions could not be saved
	// since the host started. The number alone makes no new record.
	lostWritesInput = "decisions-lost"
)

// Sources of the facts. Each fact always has the same one, because a decision
// with another source counts as a different decision.
const (
	factFromHost     = "host-readings"
	factFromSettings = "settings"
	factFromCheck    = "provider-check"
	factFromHealth   = "provider-pauses"
	factFromLimits   = "provider-limits"
	factFromModels   = "model-list"
	factFromLog      = "decision-log"
	factFromRun      = "run"
	factFromSensors  = "host-sensors"
	factFromMeasures = "local-measurements"
	factFromPlanner  = "marshal-provider"
	factFromRule     = "marshal-choice"
)

// SettingsObservation says how the observer is doing in this host run.
type SettingsObservation struct {
	// Watching is false in a process that does not own the project.
	Watching bool
	// Looks counts complete looks and LastLook is the latest one.
	Looks    int
	LastLook time.Time
	// Records counts the decisions written, by setting. A setting whose number
	// keeps growing has a restless rule.
	Records map[string]int
	// Lost counts decisions that could not be saved, FailedLooks the looks that
	// could not read the settings.
	Lost, FailedLooks int
}

type settingsObserver struct {
	polling *PollingService
	store   *store.Store
	project string
	epoch   string
	cpus    func() int

	// Only the goroutine that looks uses these.
	previous  map[string]store.SettingDecision // nil until the log was read
	gapSince  time.Time                        // when the machine's readings were first missed
	begun     bool
	intents   store.SettingIntents
	intentsAt time.Time
	running   decide.Reading[int] // workers at the last look
	silence   decide.Silence
	silenceAt time.Time

	mu     sync.Mutex
	status SettingsObservation
}

func newSettingsObserver(s *PollingService, st *store.Store, projectID string) *settingsObserver {
	return &settingsObserver{
		polling: s, store: st, project: projectID, epoch: s.Cursor().HostEpoch,
		// This is also right in a container with a processor limit.
		cpus:   func() int { return min(runtime.NumCPU(), runtime.GOMAXPROCS(0)) },
		status: SettingsObservation{Watching: true, Records: map[string]int{}},
	}
}

// startSettingsObserver starts the one observer of a project. The caller holds
// the runtime's ownerMu, or is alone with it, so the lock is read directly.
func (s *PollingService) startSettingsObserver(ctx context.Context) {
	if s.runtime == nil || s.runtime.store == nil || s.runtime.ownerLock == nil {
		return
	}
	o := newSettingsObserver(s, s.runtime.store, s.runtime.ProjectID())
	s.observer.Store(o)
	s.wg.Add(1)
	go func() {
		defer s.wg.Done()
		o.run(ctx)
	}()
}

// SettingsObservation reports what the settings observer did so far.
func (s *PollingService) SettingsObservation() SettingsObservation {
	if s == nil {
		return SettingsObservation{}
	}
	o := s.observer.Load()
	if o == nil {
		return SettingsObservation{}
	}
	o.mu.Lock()
	defer o.mu.Unlock()
	out := o.status
	out.Records = maps.Clone(out.Records)
	return out
}

func (o *settingsObserver) run(ctx context.Context) {
	ticker := time.NewTicker(settingsObserveEvery)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
		looks := o.machine()
		o.look(ctx, looks, o.polling.now())
	}
}

// look decides every observed setting once and records what differs from the
// last time.
func (o *settingsObserver) look(ctx context.Context, machine []decide.Machine, now time.Time) {
	if machineCovered(machine, now) {
		o.gapSince = time.Time{}
	} else if o.gapSince.IsZero() {
		o.gapSince = now
	}
	waiting := !o.gapSince.IsZero() && now.Sub(o.gapSince) < machineReadingsWait
	if waiting && !o.begun {
		return // The first look waits for the machine, and for the provider checks.
	}

	ctx, cancel := context.WithTimeout(ctx, settingsObserveTimeout)
	defer cancel()
	record, err := o.read(ctx, now)
	if err != nil {
		o.note(ctx, err, func(st *SettingsObservation) { st.FailedLooks++ })
		return
	}
	o.begun = true
	o.countWorkers(ctx, machine, now)
	for _, d := range o.decisions(ctx, record, machine, waiting, now) {
		if errors.Is(ctx.Err(), context.Canceled) {
			return // The host ends.
		}
		o.save(ctx, d)
	}
	o.mu.Lock()
	defer o.mu.Unlock()
	o.status.Looks++
	o.status.LastLook = now
}

// note counts a failure, but not the end of the host.
func (o *settingsObserver) note(ctx context.Context, err error, count func(*SettingsObservation)) {
	if errors.Is(ctx.Err(), context.Canceled) {
		return
	}
	slog.Debug("settings observation failed", "cause", err)
	o.mu.Lock()
	defer o.mu.Unlock()
	count(&o.status)
}

// read loads the settings, whose they are, and once the latest decisions.
func (o *settingsObserver) read(ctx context.Context, now time.Time) (store.MarshalRecord[marshal.Settings], error) {
	record, err := o.store.GetMarshalSettings(ctx, o.project)
	if err != nil {
		return record, err
	}
	if o.previous == nil {
		latest, err := o.store.LatestSettingDecisions(ctx, o.project)
		// Records of a newer Marshal cannot be read; the rules then start afresh.
		if err != nil && !errors.Is(err, store.ErrSettingDecisionFormat) {
			return record, err
		}
		o.previous = map[string]store.SettingDecision{}
		for _, d := range latest {
			o.previous[d.Key] = d // A rule itself ignores one of another scope.
		}
	}
	if o.intentsAt.IsZero() || o.intents.Revision != record.Revision || now.Sub(o.intentsAt) >= settingIntentsEvery {
		intents, err := o.store.SettingIntents(ctx, o.project)
		if err != nil {
			return record, err
		}
		o.intents, o.intentsAt = intents, now
	}
	return record, nil
}

func (o *settingsObserver) save(ctx context.Context, d store.SettingDecision) {
	o.mu.Lock()
	lost := o.status.Lost
	o.mu.Unlock()
	d.Inputs = append(d.Inputs, store.SettingDecisionInput{
		Name: lostWritesInput, Source: factFromLog, ObservedAt: d.At,
		Value: store.SettingDecisionValue{State: store.SettingValueSet, Text: strconv.Itoa(lost)},
	})
	saved, added, err := o.store.RecordSettingDecision(ctx, o.project, d)
	if err != nil {
		o.note(ctx, err, func(st *SettingsObservation) { st.Lost++ })
		return
	}
	o.previous[d.Key] = saved
	if added {
		o.mu.Lock()
		o.status.Records[d.Key]++
		o.mu.Unlock()
	}
}

// decisions asks every rule. While the machine's readings are waited for, the
// limit that needs them is left out.
func (o *settingsObserver) decisions(ctx context.Context, record store.MarshalRecord[marshal.Settings], machine []decide.Machine, waiting bool, now time.Time) []store.SettingDecision {
	settings := record.Value
	policies := map[string]settingscatalog.Policy{}
	for _, r := range settingscatalog.Registry() {
		policies[r.Key] = r.Policy
	}
	asked := func(key string, v heldValue) decide.Setting {
		return decide.Setting{
			Policy: policies[key], Previous: o.previous[key],
			Record: store.SettingDecision{
				HostEpoch: o.epoch, At: now, Mode: settings.EffectiveWorkMode(), Revision: v.revision,
				Scope: cmp.Or(v.scope, "project"), Key: key, Pin: v.pin, Stored: v.stored, Effective: v.effective,
			},
		}
	}
	setting := func(key string) decide.Setting {
		stored, _ := settingscatalog.Get(settings, key)
		pin := ""
		if intent, ok := o.intents.Find(key); ok && intent.Holder == store.SettingHeldByOwner {
			pin = string(intent.Reason)
		}
		return asked(key, heldValue{revision: record.Revision, pin: pin,
			stored: settingValue(stored), effective: settingValue(settingscatalog.Effective(settings, key))})
	}

	var out []store.SettingDecision
	if !waiting {
		out = append(out, decide.GlobalCap(setting("global-cap"), machine))
	}
	all := decide.Reading[int]{Source: factFromSettings, At: now}
	if n, err := strconv.Atoi(settingscatalog.Effective(settings, "global-cap")); err == nil {
		all.Value, all.Known = n, true
	}
	quotas := o.polling.Quotas()
	facts := map[string]providerFacts{}
	for _, id := range providerspec.WorkerIDs() {
		f := o.provider(ctx, settings, quotas, id, now)
		facts[id] = f
		if id == "claude" {
			out = append(out, decide.ClaudeCap(setting(id+"-limit"), all))
		} else {
			out = append(out, decide.ProviderCap(setting(id+"-limit"), all, f.limitPause))
		}
		out = append(out,
			decide.WorkerModel(setting(id+"-worker-model"), f.catalog),
			decide.WorkerEffort(setting(id+"-worker-effort"), f.catalog))
	}
	order := setting("failover-order")
	var candidates []decide.Provider
	for name := range strings.SplitSeq(order.Record.Effective.Text, ",") {
		name = strings.TrimSpace(name)
		if f, ok := facts[marshal.WorkerProviderID(name)]; ok {
			f.provider.ID = name // as the order spells it
			candidates = append(candidates, f.provider)
		}
	}
	out = append(out, decide.FailoverOrder(order, candidates))

	// Who checks work. The room is that of the provider's worker model.
	ready := func(ids []string) []decide.Provider {
		var out []decide.Provider
		for _, id := range ids {
			if f, ok := facts[id]; ok {
				f.provider.ID = id
				out = append(out, f.provider)
			}
		}
		return out
	}
	out = append(out,
		decide.ReviewProvider(setting("review-provider"), ready(handInReviewProviders)),
		decide.FinalProvider(setting("final-provider"), ready(MarshalProviders())),
		decide.ReworkLimit(setting("rework-limit")),
		decide.WorkerStall(setting("worker-stall-minutes"), o.silences(ctx, now)))

	// The Marshal's own model and effort hold only for the provider they were
	// chosen for.
	chat, catalog := o.marshalChat(ctx, settings, quotas, facts, now)
	model, effort := setting(settingscatalog.MarshalModelKey), setting(settingscatalog.MarshalEffortKey)
	if chat.Provider.Known {
		none := settingscatalog.MarshalModelInputRule().DefaultAlias
		chosen, level := settings.MarshalChatChoice(chat.Provider.Value)
		model.Record.Effective = settingValue(cmp.Or(chosen, none))
		effort.Record.Effective = settingValue(cmp.Or(level, none))
		if by := settings.MarshalModelProvider; by != "" && by != chat.Provider.Value {
			model.Record.Pin, effort.Record.Pin = "", "" // The owner chose nothing for this one.
		}
	}
	out = append(out, decide.MarshalModel(model, chat, catalog), decide.MarshalEffort(effort, chat, catalog))

	// The user's own preferences, and values from a file or the launch.
	user := userSettings()
	hold := decide.HoldTemperature(asked("thermal-trigger", user["thermal-trigger"]), o.criticalTemperature(now))
	limit := decide.Reading[int]{Source: factFromRule, At: now}
	if n, err := strconv.Atoi(cmp.Or(hold.Proposed.Text, hold.Effective.Text)); err == nil {
		limit.Value, limit.Known = n, true
	}
	out = append(out, hold,
		decide.ReleaseTemperature(asked("thermal-release", user["thermal-release"]), limit),
		decide.ThermalWindow(asked("thermal-window", user["thermal-window"])),
		decide.MemoryChannel(asked("memory-channel", o.memoryChannel())))
	for _, key := range []string{"manual-build-minutes", "infra-failover-streak", "infra-cooldown-seconds"} {
		out = append(out, decide.Unmeasured(setting(key)))
	}
	return append(out,
		decide.Unmeasured(asked("display-theme", user["display-theme"])),
		decide.Unmeasured(asked("display-animation", user["display-animation"])),
		decide.Unmeasured(asked("role-turn-timeout", roleTurnSetting())))
}

// heldValue is a setting as it was read. The zero value is a project setting
// that could not be read.
type heldValue struct {
	scope, pin        string
	revision          int64
	stored, effective store.SettingDecisionValue
}

// preferenceHeld reads one saved preference. A default that nobody saved is unset.
// These values are short words or numbers; other text, which only an edit by hand
// leaves there, is unknown and is not repeated.
func preferenceHeld(p settingscatalog.Preferences, key string) heldValue {
	if v := p.Values[key]; len(v) > 40 || strings.Trim(v, "abcdefghijklmnopqrstuvwxyz0123456789-") != "" {
		return heldValue{revision: p.Revision}
	}
	out := heldValue{revision: p.Revision, stored: settingValue(p.Values[key]), effective: settingValue(settingscatalog.Preference(p, key))}
	if _, saved := p.Values[key]; saved {
		out.pin = string(store.SettingIntentSaved)
		for _, c := range p.Changes { // oldest first
			if c.Key != key {
				continue
			}
			out.pin = string(store.SettingIntentSaved)
			if c.Actor == "owner" {
				out.pin = string(store.SettingIntentSet)
			}
		}
	}
	return out
}

// userSettings reads the user's preferences. When the file cannot be read, the
// values are unknown, not the defaults.
func userSettings() map[string]heldValue {
	keys := []string{"thermal-trigger", "thermal-release", "thermal-window", "display-theme", "display-animation"}
	out := map[string]heldValue{}
	for _, key := range keys {
		out[key] = heldValue{scope: "user"}
	}
	path, err := settingscatalog.PreferencesPath()
	if err != nil {
		return out
	}
	p, err := settingscatalog.ReadPreferences(path)
	if err != nil {
		return out
	}
	for _, row := range settingscatalog.UserRows(p, os.Getenv) {
		if !slices.Contains(keys, row.Key) {
			continue
		}
		v := preferenceHeld(p, row.Key)
		v.scope = "user"
		if v.effective.State == store.SettingValueSet {
			v.effective = settingValue(row.Effective)
		}
		if row.Source == "launch environment" {
			v.pin = launchPin
		}
		out[row.Key] = v
	}
	return out
}

func (o *settingsObserver) memoryChannel() heldValue {
	const key = "memory-channel"
	root := o.polling.runtime.ProjectRoot()
	path, ok := controlProjectFileSetting(root, key)
	if root == "" || !ok {
		return heldValue{}
	}
	p, err := settingscatalog.ReadScopedPreference(path, key)
	if err != nil {
		return heldValue{}
	}
	return preferenceHeld(p, key)
}

// roleTurnSetting is the limit of one Marshal turn. Only the launch sets it.
func roleTurnSetting() heldValue {
	limit := marshalRoleTurnTimeout()
	out := heldValue{stored: settingValue(""), effective: settingValue(limit.String())}
	if limit != defaultMarshalRoleTurnTimeout {
		out.pin = launchPin
	}
	return out
}

// marshalChat is what the Marshal's chat starts with when its settings name
// nothing, and what its provider offers, with that model as the default.
func (o *settingsObserver) marshalChat(ctx context.Context, settings marshal.Settings, quotas []usage.Quota, facts map[string]providerFacts, now time.Time) (decide.MarshalChat, decide.Catalog) {
	chat := decide.MarshalChat{Provider: decide.Reading[string]{Source: factFromPlanner, At: now}}
	pick := PickReadyMarshal(ctx, o.polling.runtime.ProjectRoot(), func(provider string) bool {
		f, ok := facts[provider]
		no := func(r decide.Reading[bool], bad bool) bool { return r.Known && !r.Stale && r.Value == bad }
		return ok && f.provider.Enabled && !no(f.provider.SignedIn, false) && !no(f.provider.Paused, true) && !no(f.provider.Room, false)
	})
	if pick.SetupNeeded() {
		return chat, decide.Catalog{}
	}
	id := pick.Provider
	chat.Provider.Value, chat.Provider.Known = id, true
	quota, _ := usage.DispatchQuota(quotas, id)
	listed, _, _ := cachedWorkerCatalog(id)
	out := facts[id].catalog
	out.Models.Value = offeredModels(id, listed, quota, now)
	at := func(name string) int {
		if name == "" {
			return -1
		}
		if i := slices.IndexFunc(listed.Models, func(m providers.Model) bool { return m.ID == name }); i >= 0 {
			return i
		}
		return slices.IndexFunc(listed.Models, func(m providers.Model) bool { return providers.SameModel(id, m.ID, name) })
	}
	chosen, _ := settings.MarshalChatChoice(id)
	if i := at(chosen); i >= 0 {
		out.Models.Value[i].InUse = true
	}
	const selected, own = "the one selected for this provider", "Marshal's own default"
	name, from := "", own
	switch id {
	case "claude":
		preferred, _ := o.polling.runtime.ClaudeModelPreference(ctx)
		if name = strings.TrimSpace(preferred.Model); name != "" {
			from = selected
		} else {
			name = "opus"
		}
	case "codex":
		preferred, _ := o.polling.runtime.CodexModelPreference(ctx)
		if name = strings.TrimSpace(preferred.Model); name != "" {
			from = selected
		} else {
			name = "gpt-6.2-sol"
		}
		chat.Effort, chat.EffortFrom = "high", own
		if preferred.Effort != "" {
			chat.Effort, chat.EffortFrom = preferred.Effort, selected
		}
	}
	if i := at(name); i >= 0 {
		chat.ModelFrom = from
		for j := range out.Models.Value {
			out.Models.Value[j].Default = j == i
		}
	}
	return chat, out
}

// silences is how long workers of this project were silent and still finished.
func (o *settingsObserver) silences(ctx context.Context, now time.Time) decide.Silence {
	if age := now.Sub(o.silenceAt); !o.silenceAt.IsZero() && age >= 0 && age < silencesEvery {
		return o.silence
	}
	unread := decide.Silence{Workers: decide.Reading[int]{Source: factFromMeasures}, Longest: decide.Reading[int]{Source: factFromMeasures}}
	measured, err := o.store.Measurements(ctx, o.project, store.MeasuredWorker, "")
	if err != nil {
		slog.Debug("measured workers could not be read", "cause", err)
		return unread // The next look tries again.
	}
	out, n, longest := unread, 0, time.Duration(0)
	for _, m := range measured {
		if m.Worker == nil || !m.Worker.Finished || !m.Worker.Printed {
			continue
		}
		n++
		longest = max(longest, m.Worker.LongestSilence)
	}
	out.Workers.Value, out.Workers.Known, out.Workers.At = n, true, now
	if n > 0 {
		out.Longest.Value, out.Longest.Known, out.Longest.At = int(math.Ceil(longest.Minutes())), true, now
	}
	o.silence, o.silenceAt = out, now
	return out
}

// criticalTemperature is what the processor itself calls critical, in °C. It is
// read from the sensor that the thermal rule measures; of several processors
// the most careful one counts.
func (o *settingsObserver) criticalTemperature(now time.Time) decide.Reading[int] {
	out := decide.Reading[int]{Source: factFromSensors}
	host, ok := o.polling.host.(interface {
		Sensors() hostwatch.SensorReadings
	})
	if !ok {
		return out
	}
	seen := host.Sensors()
	if seen.At.IsZero() || now.Sub(seen.At) > sensorsMaxAge {
		return out
	}
	for _, sensor := range seen.Temperatures {
		if sensor.Chip != "coretemp" || !strings.HasPrefix(sensor.Label, "Package id") || !sensor.CriticalC.Known {
			continue
		}
		if c := int(sensor.CriticalC.Value); !out.Known || c < out.Value {
			out.Value, out.Known, out.At = c, true, seen.At
		}
	}
	return out
}

func settingValue(text string) store.SettingDecisionValue {
	if text == "" {
		return store.SettingDecisionValue{State: store.SettingValueUnset}
	}
	return store.SettingDecisionValue{State: store.SettingValueSet, Text: text}
}

// machine is what the host poller read of this computer lately.
func (o *settingsObserver) machine() []decide.Machine {
	if !o.polling.PublishesHost() {
		return nil
	}
	o.polling.hostMu.Lock()
	samples := o.polling.ring.Samples()
	o.polling.hostMu.Unlock()
	cpus := o.cpus()
	out := make([]decide.Machine, 0, len(samples))
	for _, s := range samples {
		critical, known := hostCritical(s)
		out = append(out, decide.Machine{
			At:         s.At,
			CPUs:       decide.Reading[int]{Value: cpus, Known: cpus > 0, Source: factFromHost, At: s.At},
			FreeMemory: decide.Reading[uint64]{Value: s.MemAvailableBytes, Known: s.MemAvailableBytesKnown, Source: factFromHost, At: s.At},
			Critical:   decide.Reading[bool]{Value: critical, Known: known, Source: factFromHost, At: s.At},
		})
	}
	return out
}

// countWorkers puts the number of running workers beside the readings of the
// machine. When it grew since the last look, the smaller number counts: the
// earlier readings do not yet show the memory of the workers that started.
func (o *settingsObserver) countWorkers(ctx context.Context, machine []decide.Machine, now time.Time) {
	count := decide.Reading[int]{Source: factFromRun, At: now}
	_, run, err := o.store.LatestMarshalRun(ctx, o.project)
	if err == nil {
		count.Known = true
		for _, task := range run.Value.Tasks {
			if holdsWorkerSlot(task, marshal.Task{}) {
				count.Value++
			}
		}
	} else if errors.Is(err, model.ErrNotFound) {
		count.Known = true // No run, so no worker.
	}
	beside := count
	if o.running.Known && o.running.Value < count.Value {
		beside.Value = o.running.Value
	}
	for i := range machine {
		machine[i].Workers = beside
	}
	o.running = count
}

// machineCovered reports whether recent readings cover the time the rule needs.
func machineCovered(machine []decide.Machine, now time.Time) bool {
	var first, last time.Time
	for _, m := range machine {
		if !m.FreeMemory.Known || m.At.After(now) || now.Sub(m.At) > 2*decide.MachineWindow {
			continue
		}
		if first.IsZero() {
			first = m.At
		}
		last = m.At
	}
	return !first.IsZero() && last.Sub(first) >= decide.MachineWindow
}

// hostCritical applies doctor's limits for critical pressure to a host reading:
// almost no memory, swap nearly full, or a processor at 90 °C. It is unknown
// without a memory reading.
func hostCritical(s hostwatch.Sample) (critical, known bool) {
	if !s.MemAvailableBytesKnown || !s.MemTotalBytesKnown || s.MemTotalBytes == 0 {
		return false, false
	}
	critical = hostwatch.DefaultPolicy().MemoryLow(s.MemTotalBytes, s.MemAvailableBytes) &&
		float64(s.MemAvailableBytes) < .05*float64(s.MemTotalBytes)
	if s.SwapTotalBytesKnown && s.SwapFreeBytesKnown && s.SwapTotalBytes > 0 && s.SwapFreeBytes <= s.SwapTotalBytes {
		critical = critical || float64(s.SwapTotalBytes-s.SwapFreeBytes) >= .80*float64(s.SwapTotalBytes)
	}
	return critical || s.CPUPackageTempCKnown && s.CPUPackageTempC >= 90, true
}

type providerFacts struct {
	provider decide.Provider
	catalog  decide.Catalog
	// limitPause is a pause for a usage limit only.
	limitPause decide.Reading[bool]
}

// provider gathers what is known about one provider on the account in use. No
// account name, label or address leaves the readings.
func (o *settingsObserver) provider(ctx context.Context, settings marshal.Settings, quotas []usage.Quota, id string, now time.Time) providerFacts {
	quota, _ := usage.DispatchQuota(quotas, id)
	catalog, listed, listedAt := cachedWorkerCatalog(id)
	model, choice := observedWorkerModel(settings, id, catalog)

	// A pause of the whole provider does not hold a model whose own limit was
	// read with room afterwards.
	freed := id == "agy" && usage.FamilyRoomAfter(quota, model, providerHealth.MarkedAt(id), now)
	_, cooling := providerHealth.Cooling(id, now)
	f := providerFacts{
		provider: decide.Provider{
			Enabled:  settings.ProviderEnabled(id),
			SignedIn: o.signedIn(ctx, id, quota),
			Paused:   decide.Reading[bool]{Value: cooling && !freed, Known: true, Source: factFromHealth, At: now},
			Room:     modelRoom(quota, id, model, now),
			Left:     limitLeft(quota, model, now),
			ResetsAt: decide.Reading[time.Time]{Source: factFromLimits},
		},
		limitPause: decide.Reading[bool]{Value: !freed && usageLimitPauses(quota, id, now), Known: true, Source: factFromHealth, At: now},
	}
	f.provider.Installed.Source = factFromCheck
	// Before the first check has ended, nothing is known. That is not "missing".
	if check := o.polling.runtime.ProviderCheckSnapshot(id); !check.CheckedAt.IsZero() {
		f.provider.Installed = decide.Reading[bool]{Value: check.Installed, Known: true, Source: factFromCheck, At: check.CheckedAt}
	}
	window, ok := quota.ModelBindingAt(usage.UsedModel(id, model), now)
	if !ok && f.provider.Left.Known {
		window, ok = quota.BindingAt(now)
	}
	if ok && f.provider.Left.Known && !window.ResetsAt.IsZero() {
		f.provider.ResetsAt = decide.Reading[time.Time]{Value: window.ResetsAt, Known: true, Stale: f.provider.Left.Stale, Source: factFromLimits, At: f.provider.Left.At}
	}

	f.catalog = decide.Catalog{
		SignedIn: f.provider.SignedIn,
		Models:   decide.Reading[[]decide.Model]{Known: listed, Stale: listed && now.Sub(listedAt) > modelListMaxAge, Source: factFromModels, At: listedAt},
	}
	inUse := -1
	if choice != nil {
		inUse = slices.IndexFunc(catalog.Models, func(m providers.Model) bool { return m.ID == choice.ModelArg })
		if inUse < 0 {
			inUse = slices.IndexFunc(catalog.Models, func(m providers.Model) bool { return providers.SameModel(id, m.ID, choice.ModelArg) })
		}
	}
	f.catalog.Models.Value = offeredModels(id, catalog, quota, now)
	if inUse >= 0 {
		row := &f.catalog.Models.Value[inUse]
		row.InUse, row.NameEffort = true, choice.ModelStartEffort(row.ID)
	}
	return f
}

// offeredModels is what is known about each model that the provider lists, in
// its order.
func offeredModels(id string, catalog providers.Catalog, quota usage.Quota, now time.Time) []decide.Model {
	var out []decide.Model
	for _, m := range catalog.Models {
		row := decide.Model{
			ID: m.ID, Efforts: m.Efforts,
			Default: m.Default || catalog.Default != "" && providers.SameModel(id, m.ID, catalog.Default),
			Room:    modelRoom(quota, id, m.ID, now),
		}
		switch providers.StrongModelRejection(m) {
		case "":
			row.Strength = decide.Strong
		case "its strength could not be confirmed":
		default:
			row.Strength = decide.Weak
		}
		out = append(out, row)
	}
	return out
}

// observedWorkerModel is the model a worker would run on, blank when that is not
// known, and the resolved choice when the setting names a model on offer.
func observedWorkerModel(settings marshal.Settings, id string, catalog providers.Catalog) (string, *marshal.WorkerChoice) {
	named, _ := settings.WorkerDefault(id)
	choice := listedDefaultWorkerChoice(settings, id, catalog)
	if named != "" && choice != nil && choice.Model != "" {
		return choice.ModelArg, choice
	}
	if len(catalog.Models) == 0 && named != "" {
		return named, nil // Not checked against a list, but it is what is set.
	}
	if catalog.Default != "" {
		return catalog.Default, nil
	}
	if i := slices.IndexFunc(catalog.Models, func(m providers.Model) bool { return m.Default }); i >= 0 {
		return catalog.Models[i].ID, nil
	}
	return "", nil
}

// cachedWorkerCatalog is the last model list that a worker launch or a Board
// request read. It never asks the CLI.
func cachedWorkerCatalog(id string) (providers.Catalog, bool, time.Time) {
	binary, err := project.FindBinary(providerspec.Must(id).Binary)
	if err != nil {
		return providers.Catalog{}, false, time.Time{}
	}
	key := id + "\x00" + binary
	if id == "claude" {
		key = "claude-help\x00" + binary // The list its workers are checked against.
	}
	providerModelsCache.Lock()
	defer providerModelsCache.Unlock()
	row, ok := providerModelsCache.rows[key]
	if !ok {
		return providers.Catalog{}, false, time.Time{}
	}
	return copyProviderCatalog(row.catalog), true, row.at
}

// signedIn follows the order of evidence of roleAuth, without its CLI calls.
func (o *settingsObserver) signedIn(ctx context.Context, id string, quota usage.Quota) decide.Reading[bool] {
	out := decide.Reading[bool]{Source: factFromCheck}
	check := o.polling.runtime.ProviderCheckSnapshot(id)
	switch {
	case check.Auth.Status == AuthStatusSignedIn, check.Auth.Status == AuthStatusNotSignedIn:
		out.Value, out.Known, out.At = check.Auth.Status == AuthStatusSignedIn, true, check.Auth.ObservedAt
	case quota.Reason == usage.ReasonNotSignedIn:
		out.Known, out.At = true, quota.ReadAt
	case id == "codex":
	case quota.Known && !quota.Stale && quota.Err == "" && (quota.From == "Claude subscription" || quota.From == "agy /usage"):
		out.Value, out.Known, out.At = true, true, quota.AsOf
	case check.Version != "":
		profile, err := o.store.GetHarnessProfile(ctx, marshalHarnessName(id))
		if err == nil && profile != nil && profile.ProbeEvidenceID != "" && !profile.ExpiresAt.IsZero() &&
			profile.IsFresh(o.polling.now()) && profile.InstalledVersion == check.Version {
			out.Value, out.Known, out.At = true, true, profile.ProbedAt
		}
	}
	return out
}

// limitLeft is the percentage left of the limit that model runs on.
func limitLeft(q usage.Quota, model string, now time.Time) decide.Reading[int] {
	left, known := q.UsedLeft(model, now)
	return decide.Reading[int]{Value: left, Known: known, Source: factFromLimits, At: q.AsOf,
		Stale: known && (q.Stale || q.Err != "" || q.Provider == "codex" && q.CodexStaleAt(now))}
}

// modelRoom reports whether model may start work now. A limit that a worker ran
// into counts before the provider's next report shows it.
func modelRoom(q usage.Quota, id, model string, now time.Time) decide.Reading[bool] {
	left := limitLeft(q, model, now)
	out := decide.Reading[bool]{Value: HasDispatchRoom(id, left.Value), Known: left.Known, Stale: left.Stale, Source: factFromLimits, At: left.At}
	used := usage.UsedModel(id, model)
	if used != "" && modelLimited(id, used, now) || id == "agy" && agyModelCooling(q, used, now) {
		out.Value, out.Known, out.Stale, out.At = false, true, false, now
	}
	return out
}

// usageLimitPauses reports whether a usage limit pauses the whole provider. A
// pause after failures, or after a worker that hung, is not one.
func usageLimitPauses(q usage.Quota, id string, now time.Time) bool {
	if providerHealth.usageLimited(id, now) {
		return true
	}
	if id != "agy" {
		return false
	}
	// agy's limits are per model group: it is paused when no group is left.
	groups := map[string]bool{}
	for _, w := range q.Windows {
		if family, _ := usage.SplitLabel(w.Label); family != "" {
			groups[family] = true
		}
	}
	for family := range groups {
		if _, cooling := providerHealth.Cooling(agyGroupHealthKey(family), now); !cooling {
			return false
		}
	}
	return len(groups) > 0
}

// usageLimited reports whether the pause noted for provider itself is for a
// usage limit, not after failures or after a worker that hung.
func (h *ProviderHealth) usageLimited(provider string, now time.Time) bool {
	e := h.recorded(provider)
	return now.Before(e.until) && !strings.HasPrefix(e.reason, "infrastructure failure") &&
		!strings.Contains(strings.ToLower(e.reason), "worker stalled:")
}

// recorded is the pause noted for provider itself. Unlike Cooling it does not
// let a later pause of codex after failures hide its usage limit.
func (h *ProviderHealth) recorded(provider string) providerHealthEntry {
	h.mu.RLock()
	defer h.mu.RUnlock()
	return h.entries[quotaHealthKey(providerHealthKey(provider), "")]
}

package app

import (
	"context"
	"errors"
	"log/slog"
	"maps"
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
	"github.com/Zen1th53/marshal/internal/project"
	"github.com/Zen1th53/marshal/internal/settingscatalog"
	"github.com/Zen1th53/marshal/internal/store"
	"github.com/Zen1th53/marshal/internal/usage"
)

// The settings observer writes down what Marshal would choose for a few
// settings, and why. It only watches: it changes no setting, start, provider,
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
			if d.Scope == "project" {
				o.previous[d.Key] = d
			}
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
	setting := func(key string) decide.Setting {
		stored, _ := settingscatalog.Get(settings, key)
		pin := ""
		if intent, ok := o.intents.Find(key); ok && intent.Holder == store.SettingHeldByOwner {
			pin = string(intent.Reason)
		}
		return decide.Setting{
			Policy: policies[key], Previous: o.previous[key],
			Record: store.SettingDecision{
				HostEpoch: o.epoch, At: now, Mode: settings.EffectiveWorkMode(), Revision: record.Revision,
				Scope: "project", Key: key, Pin: pin,
				Stored: settingValue(stored), Effective: settingValue(settingscatalog.Effective(settings, key)),
			},
		}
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
	return append(out, decide.FailoverOrder(order, candidates))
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
	for i, m := range catalog.Models {
		row := decide.Model{
			ID: m.ID, Efforts: m.Efforts, InUse: i == inUse,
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
		if row.InUse {
			row.NameEffort = choice.ModelStartEffort(m.ID)
		}
		f.catalog.Models.Value = append(f.catalog.Models.Value, row)
	}
	return f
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
	if e := providerHealth.recorded(id); now.Before(e.until) && !strings.HasPrefix(e.reason, "infrastructure failure") &&
		!strings.Contains(strings.ToLower(e.reason), "worker stalled:") {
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

// recorded is the pause noted for provider itself. Unlike Cooling it does not
// let a later pause of codex after failures hide its usage limit.
func (h *ProviderHealth) recorded(provider string) providerHealthEntry {
	h.mu.RLock()
	defer h.mu.RUnlock()
	return h.entries[quotaHealthKey(providerHealthKey(provider), "")]
}

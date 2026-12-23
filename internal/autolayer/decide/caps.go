// Package decide says what Marshal would choose for a setting, and why. Every
// rule is a pure function of facts the caller measured: it reads no clock and no
// file, and starts nothing. Its result is a record for the decision log, never
// permission to act; the value in use stays as it is.
//
// A rule needs its facts. When one is missing or stale the choice is unknown, and
// the reason text says which. A value the owner pinned stays: the record then
// says what Marshal would have chosen.
package decide

import (
	"cmp"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/Zen1th53/marshal/internal/settingscatalog"
	"github.com/Zen1th53/marshal/internal/store"
)

// Reading is one measured fact. The zero value is unknown.
type Reading[T any] struct {
	Value T
	Known bool
	// Stale marks a value that is too old to decide on.
	Stale bool
	// Source is a short lower-case code such as "resources", never a path.
	Source string
	At     time.Time
}

func (r Reading[T]) usable() bool { return r.Known && !r.Stale }

// Setting is one setting as the caller read it.
type Setting struct {
	// Record holds what the caller knows: host run, time, mode, settings
	// revision, scope, key, pin, and the stored and effective values. The
	// effective value is what the saved settings give, not a limit that was
	// lowered for a while. A rule fills in the rest.
	Record store.SettingDecision
	Policy settingscatalog.Policy
	// Previous is the latest record of this setting in the log, if any. It keeps
	// a choice steady while the readings move a little.
	Previous store.SettingDecision
}

const (
	ruleVersion = "1"
	// globalCapVersion 2 counts the workers that already run.
	globalCapVersion = "2"

	// maxWorkers is the most workers Marshal chooses by itself. More than that
	// is the owner's choice.
	maxWorkers = 12
	// workerMemory is the free memory one worker needs.
	workerMemory = 2 << 30

	// MachineWindow is how long the machine's readings must cover before they
	// count, so that a short peak changes nothing.
	MachineWindow = time.Minute
	// machineMaxAge is the age at which a reading no longer counts.
	machineMaxAge = 2 * MachineWindow
)

// Machine is one look at the computer.
type Machine struct {
	At   time.Time
	CPUs Reading[int] // processors Marshal may use
	// FreeMemory is the memory available to new programs, in bytes.
	FreeMemory Reading[uint64]
	// Workers is how many workers ran at that time. They already hold their
	// memory, so FreeMemory only says how many more fit beside them.
	Workers Reading[int]
	// Critical reports critical pressure. An unknown one lowers nothing.
	Critical Reading[bool]
}

// GlobalCap chooses how many workers may run at once: half the processors, no
// more than run already plus one for each 2 GiB of free memory, and one worker
// under lasting critical pressure. While it is not known how many run, the
// memory allows at least the number for the free part, and the reason says so.
// It never chooses more than the value in use. The looks may be in any order.
func GlobalCap(s Setting, looks []Machine) store.SettingDecision {
	d := begin(s, "caps.global")
	d.RuleVersion = globalCapVersion
	looks = slices.Clone(looks)
	slices.SortStableFunc(looks, func(a, b Machine) int { return a.At.Compare(b.At) })
	var latest Machine
	if len(looks) > 0 {
		latest = looks[len(looks)-1]
	}
	var usable []Machine
	for _, m := range looks {
		age := d.At.Sub(m.At)
		if age >= 0 && age <= machineMaxAge && m.CPUs.usable() && m.CPUs.Value > 0 && m.FreeMemory.usable() && m.FreeMemory.Value > 0 {
			usable = append(usable, m)
		}
	}
	if len(usable) > 0 {
		latest = usable[len(usable)-1]
	}
	d.Inputs = []store.SettingDecisionInput{
		input("cpu-effective", latest.CPUs),
		input("memory-free-bytes", latest.FreeMemory),
		input("pressure-critical", latest.Critical),
		input("workers-running", latest.Workers),
	}
	approved, ok := number(d.Effective)
	switch {
	case !open(&d, s):
		return d
	case !ok:
		return unknown(d, "The limit in use could not be read.")
	case len(usable) == 0:
		return unknown(d, "The processors or the free memory of this computer are not known.")
	case latest.At.Sub(usable[0].At) < MachineWindow:
		return unknown(d, "The computer has not been measured for long enough yet.")
	}

	low, high := maxWorkers, 1
	for _, m := range usable {
		n := m.workers()
		low, high = min(low, n), max(high, n)
	}
	n := low
	if previous, ok := number(s.previous(d)); ok {
		n = min(max(previous, low), high)
	}
	n = min(n, approved)

	// The reason describes the latest look; when that look alone would give
	// another number, the text says that the choice waits.
	why := fmt.Sprintf("%d processors and %.1f GiB of free memory", latest.CPUs.Value, float64(latest.FreeMemory.Value)/(1<<30))
	if running := latest.running(); running > 0 {
		why += " beside " + workers(running) + " already running"
	}
	if latest.Critical.usable() && latest.Critical.Value {
		why += ", under critical pressure"
	}
	switch now := latest.workers(); {
	case now == n:
		why += " allow this many"
	case now > n && n == approved:
		why += " have room for more than the limit in use, and raising it is the owner's choice"
	default:
		why += fmt.Sprintf(" allow %d now; the number changes only when the readings stay there", min(now, approved))
	}
	why += "."
	if critical := latest.Critical.usable() && latest.Critical.Value; !critical && !latest.Workers.usable() &&
		latest.byMemory() < min(latest.CPUs.Value/2, maxWorkers, approved) {
		why += " It is not known how many workers run now; with some running, there is room for more."
	}
	return propose(d, s, strconv.Itoa(n), workers(n)+": "+why)
}

func (m Machine) workers() int {
	if m.Critical.usable() && m.Critical.Value {
		return 1
	}
	return max(1, min(m.CPUs.Value/2, m.byMemory(), maxWorkers))
}

// byMemory is how many workers the memory holds in all: those that run and
// those that still fit.
func (m Machine) byMemory() int {
	return m.running() + int(min(m.FreeMemory.Value/workerMemory, maxWorkers))
}

// running is the known number of running workers, or 0.
func (m Machine) running() int {
	if !m.Workers.usable() {
		return 0
	}
	return min(max(m.Workers.Value, 0), maxWorkers)
}

// ClaudeCap keeps the Claude limit within the limit for all workers. It only
// ever lowers it: raising it is the owner's choice.
func ClaudeCap(s Setting, all Reading[int]) store.SettingDecision {
	d := begin(s, "caps.claude")
	d.Inputs = []store.SettingDecisionInput{input("global-cap", all)}
	n, ok := withinAll(&d, s, all)
	if !ok {
		return d
	}
	if n == all.Value {
		return propose(d, s, strconv.Itoa(n), workers(n)+": the limit for all workers.")
	}
	return propose(d, s, strconv.Itoa(n), workers(n)+": the limit in use. Raising it is the owner's choice.")
}

// ProviderCap keeps the limit of Codex, agy or OpenCode within the limit for all
// workers, and gives one while a usage limit pauses the provider. That number
// allows no start: a paused provider still waits for its reset. A pause after
// failures is not a usage limit and must not be passed as one.
func ProviderCap(s Setting, all Reading[int], paused Reading[bool]) store.SettingDecision {
	d := begin(s, "caps.provider")
	d.Inputs = []store.SettingDecisionInput{input("global-cap", all), input("provider-paused", paused)}
	n, ok := withinAll(&d, s, all)
	switch {
	case !ok:
		return d
	case !paused.usable():
		return unknown(d, "It is not known whether a usage limit pauses this provider.")
	case paused.Value:
		return propose(d, s, "1", "1 worker: a usage limit pauses this provider, and it starts nothing before the limit resets.")
	case n == all.Value:
		return propose(d, s, strconv.Itoa(n), workers(n)+": the limit for all workers.")
	}
	return propose(d, s, strconv.Itoa(n), workers(n)+": the limit in use, and no usage limit pauses this provider.")
}

// withinAll is the limit in use, but no more than the limit for all workers.
// When it reports false, d already says why there is no choice.
func withinAll(d *store.SettingDecision, s Setting, all Reading[int]) (int, bool) {
	approved, ok := number(d.Effective)
	switch {
	case !open(d, s):
	case !ok:
		*d = unknown(*d, "The limit in use could not be read.")
	case !all.usable() || all.Value < 1:
		*d = unknown(*d, "The limit for all workers is not known.")
	default:
		return min(approved, all.Value), true
	}
	return 0, false
}

func workers(n int) string {
	if n == 1 {
		return "1 worker"
	}
	return strconv.Itoa(n) + " workers"
}

// begin starts the record of a rule with everything the caller read. The choice
// is unknown until the rule makes one.
func begin(s Setting, rule string) store.SettingDecision {
	d := s.Record
	d.Rule, d.RuleVersion, d.Outcome = rule, ruleVersion, store.SettingDecisionObserved
	d.Decider = s.Policy.Decider
	d.Proposed, d.Effect = store.SettingDecisionValue{}, settingscatalog.EffectUnknown
	d.Inputs, d.Rejected, d.Why = nil, nil, ""
	return d
}

// open reports whether Marshal may have a choice for this setting at all. When
// it may not, the record says so.
func open(d *store.SettingDecision, s Setting) bool {
	if s.Policy.Decider.Automatic() {
		return true
	}
	if s.Policy.Decider == settingscatalog.DeciderFixed {
		*d = unknown(*d, "This edition fixes the value.")
	} else {
		*d = unknown(*d, "This setting is not Marshal's to choose.")
	}
	return false
}

func unknown(d store.SettingDecision, why string) store.SettingDecision {
	d.Why = why
	return d
}

func propose(d store.SettingDecision, s Setting, text, why string) store.SettingDecision {
	d.Proposed = value(text)
	d.Effect = s.Policy.Compare(policyValue(s.Policy, d.Effective), policyValue(s.Policy, d.Proposed))
	d.Why = why
	if d.Pin != "" && d.Proposed != d.Effective {
		d.Why += " The owner's own value stays."
	}
	return d
}

// previous is the last choice the same rule made for the same setting in use. A
// changed setting starts afresh.
func (s Setting) previous(d store.SettingDecision) store.SettingDecisionValue {
	p := s.Previous
	if p.Key != d.Key || p.Scope != d.Scope || p.Rule != d.Rule || p.RuleVersion != d.RuleVersion || p.Effective != d.Effective {
		return store.SettingDecisionValue{}
	}
	return p.Proposed
}

func value(text string) store.SettingDecisionValue {
	return store.SettingDecisionValue{State: store.SettingValueSet, Text: text}
}

func policyValue(p settingscatalog.Policy, v store.SettingDecisionValue) settingscatalog.PolicyValue {
	switch v.State {
	case store.SettingValueSet:
		return p.Stored(v.Text)
	case store.SettingValueUnset:
		return settingscatalog.UnsetValue()
	}
	return settingscatalog.PolicyValue{}
}

// number reads a limit of at least one.
func number(v store.SettingDecisionValue) (int, bool) {
	if v.State != store.SettingValueSet {
		return 0, false
	}
	n, err := strconv.Atoi(v.Text)
	return n, err == nil && n > 0
}

func input[T any](name string, r Reading[T]) store.SettingDecisionInput {
	in := store.SettingDecisionInput{Name: name, Source: cmp.Or(r.Source, "none"), ObservedAt: r.At}
	if text := strings.TrimSpace(fmt.Sprint(r.Value)); r.Known && text != "" {
		in.Value, in.Stale = value(text), r.Stale
	}
	return in
}

package decide

import (
	"cmp"
	"fmt"
	"slices"
	"strconv"
	"strings"

	"github.com/Zen1th53/marshal/internal/store"
)

const (
	// anyProvider lets Marshal pick the reviewer or checker each time.
	anyProvider = "any"
	// marshalDefault is how the settings write that the owner chose nothing for
	// the Marshal's own model or effort.
	marshalDefault = "provider default"

	// maxRework is how often Marshal sends a task back by itself.
	maxRework = 5

	// Until so many workers were measured, their silence says nothing. A window
	// is twice the longest one, in steps, and never very short.
	quietWorkers  = 20
	quietStep     = 5
	shortestStall = 10

	// The machine is held this far below the temperature that its processor
	// calls critical, but never at one that normal work reaches.
	belowCritical = 10
	coolestHold   = 60
	// holdGap keeps hold and release apart, so that work does not start and stop.
	holdGap = 5
)

// ReviewProvider chooses who reviews a hand-in.
func ReviewProvider(s Setting, providers []Provider) store.SettingDecision {
	return checker(s, "checks.review", "for each task", providers)
}

// FinalProvider chooses who makes the final check.
func FinalProvider(s Setting, providers []Provider) store.SettingDecision {
	return checker(s, "checks.final", "for each run", providers)
}

// checker keeps a named provider that is ready and otherwise leaves the pick
// open. It never names one itself: who built the work is not known here, and the
// pick prefers another provider than that one.
func checker(s Setting, rule, when string, providers []Provider) store.SettingDecision {
	d := begin(s, rule)
	named := cmp.Or(d.Effective.Text, anyProvider)
	refused := "not-checked"
	var ready []string
	uncertain := false
	for _, p := range providers {
		why := unready(p, true)
		unsure := why == "install-unknown" || why == "sign-in-unknown"
		uncertain = uncertain || unsure
		d.Inputs = append(d.Inputs, input(p.ID+".ready", Reading[bool]{
			Value: why == "", Known: !unsure, Source: p.Installed.Source, At: p.Installed.At}))
		if why == "" {
			ready = append(ready, p.ID)
		}
		if p.ID == named {
			refused = why
		}
	}
	switch {
	case !open(&d, s):
		return d
	case d.Effective.State != store.SettingValueSet && d.Effective.State != store.SettingValueUnset:
		return unknown(d, "The value in use could not be read.")
	}
	warning := ""
	if named != anyProvider {
		if refused == "" {
			return propose(d, s, named, named+": the provider in use, and it is ready.")
		}
		d.Rejected = []store.SettingDecisionRejected{{Value: d.Effective, Reason: refused}}
		warning = " The provider in use is not known to be ready."
	}
	switch {
	case len(ready) > 0:
		return propose(d, s, anyProvider, "any: Marshal picks "+when+" and prefers a provider that did not build the work. Ready now: "+strings.Join(ready, ", ")+"."+warning)
	case uncertain:
		return unknown(d, "It is not known whether any provider is ready to check work."+warning)
	}
	return unknown(d, "No provider is ready to check work now."+warning)
}

// ReworkLimit keeps the number of times a task goes back to its worker, up to
// the most that Marshal chooses by itself.
func ReworkLimit(s Setting) store.SettingDecision {
	d := begin(s, "checks.rework")
	n, ok := count(d.Effective)
	switch {
	case !open(&d, s):
		return d
	case !ok:
		return unknown(d, "The limit in use could not be read.")
	case n > maxRework:
		return propose(d, s, strconv.Itoa(maxRework), fmt.Sprintf("%d returns: the most Marshal chooses by itself.", maxRework))
	case n == 0:
		return propose(d, s, "0", "No returns: the limit in use. Raising it is the owner's choice.")
	case n == 1:
		return propose(d, s, "1", "1 return: the limit in use. Raising it is the owner's choice.")
	}
	return propose(d, s, strconv.Itoa(n), strconv.Itoa(n)+" returns: the limit in use. Raising it is the owner's choice.")
}

// Silence is how long workers printed nothing and then went on.
type Silence struct {
	Workers Reading[int] // workers measured that finished their work
	Longest Reading[int] // the longest silence of any of them, in minutes, rounded up
}

// WorkerStall chooses after how many silent minutes a worker counts as stalled:
// twice the longest silence of workers that finished. It never chooses more than
// the value in use; where that is off, any number is stricter.
func WorkerStall(s Setting, seen Silence) store.SettingDecision {
	d := begin(s, "checks.stall")
	d.Inputs = []store.SettingDecisionInput{
		input("workers-measured", seen.Workers),
		input("longest-silence-minutes", seen.Longest),
	}
	approved, ok := count(d.Effective)
	switch {
	case !open(&d, s):
		return d
	case !ok:
		return unknown(d, "The limit in use could not be read.")
	case !seen.Workers.usable() || !seen.Longest.usable():
		return unknown(d, "It is not known how long workers are silent here.")
	case seen.Workers.Value < quietWorkers:
		return unknown(d, fmt.Sprintf("Fewer than %d workers have been measured here.", quietWorkers))
	}
	want := max(shortestStall, (2*seen.Longest.Value+quietStep-1)/quietStep*quietStep)
	// A little less silence than before does not shorten the window at once.
	if before, ok := number(s.previous(d)); ok && before > want && before-want <= quietStep {
		want = before
	}
	silence := fmt.Sprintf("workers that finished were silent for at most %d min", seen.Longest.Value)
	if approved > 0 && want >= approved {
		why := " min: the limit in use; " + silence + "."
		if want > approved {
			why += " Raising the limit is the owner's choice."
		}
		return propose(d, s, strconv.Itoa(approved), strconv.Itoa(approved)+why)
	}
	return propose(d, s, strconv.Itoa(want), fmt.Sprintf("%d min: %s, and this leaves twice that.", want, silence))
}

// HoldTemperature chooses at which temperature new workers are held back. It may
// only lower the value in use, by what the processor itself calls critical.
func HoldTemperature(s Setting, critical Reading[int]) store.SettingDecision {
	d := begin(s, "checks.hold")
	d.Inputs = []store.SettingDecisionInput{input("cpu-critical-celsius", critical)}
	approved, ok := number(d.Effective)
	switch {
	case !open(&d, s):
		return d
	case !ok:
		return unknown(d, "The temperature in use could not be read.")
	case !critical.usable():
		return unknown(d, "This computer does not say which temperature is critical for its processor.")
	}
	want := max(coolestHold, critical.Value-belowCritical)
	limit := fmt.Sprintf("the processor calls %d °C critical", critical.Value)
	if want < approved {
		return propose(d, s, strconv.Itoa(want), fmt.Sprintf("%d °C: %s, and new workers should wait well before that.", want, limit))
	}
	return propose(d, s, strconv.Itoa(approved), fmt.Sprintf("%d °C: the value in use; %s.", approved, limit))
}

// ReleaseTemperature chooses at which temperature work goes on again: the value
// in use, but clearly below the one that holds work back.
func ReleaseTemperature(s Setting, hold Reading[int]) store.SettingDecision {
	d := begin(s, "checks.release")
	d.Inputs = []store.SettingDecisionInput{input("hold-celsius", hold)}
	approved, ok := number(d.Effective)
	switch {
	case !open(&d, s):
		return d
	case !ok:
		return unknown(d, "The temperature in use could not be read.")
	case !hold.usable() || hold.Value <= holdGap:
		return unknown(d, "It is not known at which temperature work is held back.")
	}
	if want := hold.Value - holdGap; want < approved {
		return propose(d, s, strconv.Itoa(want), fmt.Sprintf("%d °C: %d degrees below the %d °C that hold work back.", want, holdGap, hold.Value))
	}
	return propose(d, s, strconv.Itoa(approved), fmt.Sprintf("%d °C: the value in use, clearly below the %d °C that hold work back.", approved, hold.Value))
}

// ThermalWindow keeps the time over which temperatures are averaged.
func ThermalWindow(s Setting) store.SettingDecision {
	d := begin(s, "checks.thermal-window")
	n, ok := number(d.Effective)
	switch {
	case !open(&d, s):
		return d
	case !ok:
		return unknown(d, "The time in use could not be read.")
	}
	return propose(d, s, strconv.Itoa(n), fmt.Sprintf("%d s: the time in use. There is no record yet that favours another.", n))
}

// MemoryChannel leaves the way that project memory reaches a provider open, so
// that each start uses one the provider supports.
func MemoryChannel(s Setting) store.SettingDecision {
	d := begin(s, "checks.memory-channel")
	switch {
	case !open(&d, s):
		return d
	case d.Effective.State != store.SettingValueSet:
		return unknown(d, "The value in use could not be read.")
	}
	return propose(d, s, "auto", "auto: each start uses the simplest way that its provider supports.")
}

// MarshalChat is what the Marshal's own chat starts with when its settings name
// nothing.
type MarshalChat struct {
	Provider Reading[string] // the provider that runs the Marshal
	// ModelFrom says in words where the catalogue's default model comes from. It
	// is blank when that is the provider's own default.
	ModelFrom string
	// Effort is the effort that the chat asks for, blank when it asks for none,
	// and EffortFrom says in words where it comes from.
	Effort, EffortFrom string
}

// MarshalModel chooses the model of the Marshal's own chat, by the rule for
// workers. The catalogue is that of the provider that runs the Marshal.
func MarshalModel(s Setting, chat MarshalChat, c Catalog) store.SettingDecision {
	return marshalChoice(s, "marshal.model", chat.Provider, c, func(s Setting, c Catalog) store.SettingDecision {
		d := WorkerModel(s, c)
		if chat.ModelFrom != "" {
			d.Why = strings.Replace(d.Why, "the provider's default", chat.ModelFrom, 1)
		}
		return d
	})
}

// MarshalEffort chooses the effort of the Marshal's own chat in the same way.
func MarshalEffort(s Setting, chat MarshalChat, c Catalog) store.SettingDecision {
	return marshalChoice(s, "marshal.effort", chat.Provider, c, func(s Setting, c Catalog) store.SettingDecision {
		d := WorkerEffort(s, c)
		if d.Proposed != value(providerChoice) || chat.Effort == "" {
			return d
		}
		start := "the chat starts with " + chat.Effort + ", " + chat.EffortFrom + "."
		if d.Effective.State == store.SettingValueSet {
			d.Why = "The model does not list the effort in use. Without one, " + start
		} else {
			d.Why = "No effort is set, so " + start + " There is no record yet that favours another."
		}
		return d
	})
}

func marshalChoice(s Setting, rule string, provider Reading[string], c Catalog, choose func(Setting, Catalog) store.SettingDecision) store.SettingDecision {
	d := begin(s, rule)
	named := input("marshal-provider", provider)
	d.Inputs = []store.SettingDecisionInput{named}
	switch {
	case !open(&d, s):
		return d
	case !provider.usable() || provider.Value == "":
		return unknown(d, "It is not known which provider runs the Marshal.")
	case !slices.Contains([]string{"claude", "codex"}, provider.Value):
		return unknown(d, "The Marshal takes no such choice on "+provider.Value+".")
	}
	// The worker rules write "nothing chosen" in another way, and must not judge
	// the owner's value by it.
	asked := s
	asked.Record.Pin = ""
	if d.Effective == value(marshalDefault) {
		asked.Record.Effective = store.SettingDecisionValue{State: store.SettingValueUnset}
	}
	d = choose(asked, c)
	d.Rule, d.Pin, d.Effective = rule, s.Record.Pin, s.Record.Effective
	d.Inputs = append(d.Inputs, named)
	if d.Proposed.State != store.SettingValueSet {
		return d
	}
	text := d.Proposed.Text
	if text == providerChoice {
		text = marshalDefault
	}
	return propose(d, s, text, d.Why)
}

// unmeasured names the fact that is missing for a setting that no rule can
// choose yet.
var unmeasured = map[string]string{
	"manual-build-minutes":   "How long Manual builds take is not measured yet.",
	"role-turn-timeout":      "How long the Marshal's turns take is not measured yet.",
	"infra-failover-streak":  "How many failures in a row a provider recovers from is not measured yet.",
	"infra-cooldown-seconds": "How long a provider's failures last is not measured yet.",
	"display-theme":          "Every terminal has its own colours, and Marshal does not record them here.",
	"display-animation":      "Every terminal is different, and Marshal does not record here whether motion suits it.",
}

// Unmeasured records that there is no choice for a setting, and which fact is
// missing. The owner's value and the value in use are kept with it.
func Unmeasured(s Setting) store.SettingDecision {
	d := begin(s, "checks.unmeasured")
	if !open(&d, s) {
		return d
	}
	return unknown(d, cmp.Or(unmeasured[d.Key], "What this choice needs is not measured yet."))
}

// count reads a number that may be 0.
func count(v store.SettingDecisionValue) (int, bool) {
	if v.State != store.SettingValueSet {
		return 0, false
	}
	n, err := strconv.Atoi(v.Text)
	return n, err == nil && n >= 0
}

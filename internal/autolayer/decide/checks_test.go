package decide

import (
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/Zen1th53/marshal/internal/marshal"
	"github.com/Zen1th53/marshal/internal/settingscatalog"
	"github.com/Zen1th53/marshal/internal/store"
)

// limited is a number that Marshal may choose, where a higher one is weaker.
func limited(key, effective string, zero settingscatalog.ZeroMeaning) Setting {
	one := int64(1)
	s := automatic(key, effective)
	s.Policy.Range.Min, s.Policy.Zero, s.Policy.Weaker = &one, zero, settingscatalog.HigherWeaker
	return s
}

func TestCheckerProvider(t *testing.T) {
	codex, claude, agy := ready("codex", 50), ready("claude", 50), ready("agy", 50)
	paused := but(claude, func(p *Provider) { p.Paused = read(true) })
	unread := but(claude, func(p *Provider) { p.SignedIn = Reading[bool]{} })
	off := but(claude, func(p *Provider) { p.Enabled = false })
	for name, c := range map[string]struct {
		inUse     string
		providers []Provider
		want, why string
		rejected  string
	}{
		"any":                     {"any", []Provider{codex, claude, agy}, "any", "Ready now: codex, claude, agy", ""},
		"any, one paused":         {"any", []Provider{codex, paused}, "any", "Ready now: codex.", ""},
		"named and ready":         {"claude", []Provider{codex, claude}, "claude", "it is ready", ""},
		"named and paused":        {"claude", []Provider{codex, paused}, "any", "not known to be ready", "paused"},
		"named, sign-in unread":   {"claude", []Provider{codex, unread}, "any", "not known to be ready", "sign-in-unknown"},
		"named and switched off":  {"claude", []Provider{codex, off}, "any", "", "disabled"},
		"named, never checked":    {"opencode", []Provider{codex}, "any", "", "not-checked"},
		"nobody is ready":         {"any", []Provider{paused, off}, "", "No provider is ready", ""},
		"nobody is known":         {"any", []Provider{unread}, "", "not known whether", ""},
		"nobody at all":           {"any", nil, "", "No provider is ready", ""},
		"named, nobody else then": {"claude", []Provider{paused}, "", "not known to be ready", "paused"},
	} {
		t.Run(name, func(t *testing.T) {
			for _, rule := range []func(Setting, []Provider) store.SettingDecision{ReviewProvider, FinalProvider} {
				d := rule(automatic("review-provider", c.inUse), c.providers)
				check(t, d, c.want, c.why)
				got := ""
				for _, r := range d.Rejected {
					got += r.Reason
				}
				if got != c.rejected {
					t.Errorf("rejected %q, want %q", got, c.rejected)
				}
			}
		})
	}
	s := automatic("final-provider", "any")
	s.Record.Effective = store.SettingDecisionValue{}
	check(t, FinalProvider(s, []Provider{codex}), "", "could not be read")
}

func TestReworkLimit(t *testing.T) {
	for inUse, c := range map[string]struct{ want, why string }{
		"2": {"2", "2 returns: the limit in use"}, "1": {"1", "1 return:"}, "0": {"0", "No returns"},
		"5": {"5", "in use"}, "9": {"5", "the most"}, "-1": {"", "could not"}, "x": {"", "could not"},
	} {
		check(t, ReworkLimit(limited("rework-limit", inUse, settingscatalog.ZeroNone)), c.want, c.why)
	}
}

func TestWorkerStall(t *testing.T) {
	seen := func(workers, longest int) Silence { return Silence{read(workers), read(longest)} }
	for name, c := range map[string]struct {
		inUse     string
		seen      Silence
		want, why string
	}{
		"short silences":    {"15", seen(20, 3), "10", "twice that"},
		"rounded up":        {"60", seen(20, 11), "25", "at most 11 min"},
		"as much as in use": {"15", seen(20, 7), "15", "limit in use"},
		"more than in use":  {"15", seen(20, 14), "15", "the owner's choice"},
		"off":               {"0", seen(20, 14), "30", "twice that"},
		"too few workers":   {"15", seen(19, 3), "", "Fewer than 20"},
		"none measured":     {"15", Silence{Workers: read(0)}, "", "not known"},
		"not read":          {"15", Silence{}, "", "not known"},
		"old reading":       {"15", Silence{stale(30), read(3)}, "", "not known"},
		"unreadable":        {"soon", seen(20, 3), "", "could not be read"},
	} {
		t.Run(name, func(t *testing.T) {
			check(t, WorkerStall(limited("worker-stall-minutes", c.inUse, settingscatalog.ZeroDisabled), c.seen), c.want, c.why)
		})
	}

	// One step less does not shorten the window; more silence widens it at once.
	s := limited("worker-stall-minutes", "60", settingscatalog.ZeroDisabled)
	for _, step := range []struct {
		longest int
		want    string
	}{{10, "20"}, {8, "20"}, {11, "25"}, {10, "25"}, {5, "10"}} {
		d := WorkerStall(s, seen(30, step.longest))
		check(t, d, step.want, "")
		s.Previous = d
	}
}

func TestTemperatures(t *testing.T) {
	hot := func(key, inUse string) Setting { return limited(key, inUse, "") }
	for name, c := range map[string]struct {
		inUse     string
		critical  Reading[int]
		want, why string
	}{
		"usual processor":   {"90", read(100), "90", "in use"},
		"careful processor": {"90", read(95), "85", "95 °C critical"},
		"never raised":      {"80", read(110), "80", "in use"},
		"odd limit":         {"90", read(40), "60", ""},
		"not said":          {"90", Reading[int]{}, "", "does not say"},
		"old":               {"90", stale(100), "", "does not say"},
		"unreadable":        {"", read(100), "", "could not be read"},
	} {
		t.Run(name, func(t *testing.T) {
			check(t, HoldTemperature(hot("thermal-trigger", c.inUse), c.critical), c.want, c.why)
		})
	}
	for name, c := range map[string]struct {
		inUse     string
		hold      Reading[int]
		want, why string
	}{
		"apart":      {"85", read(90), "85", "in use"},
		"too close":  {"88", read(90), "85", "5 degrees below"},
		"lower hold": {"85", read(80), "75", "5 degrees below"},
		"not known":  {"85", Reading[int]{}, "", "not known"},
		"odd hold":   {"85", read(5), "", "not known"},
		"unreadable": {"x", read(90), "", "could not be read"},
	} {
		t.Run(name, func(t *testing.T) {
			check(t, ReleaseTemperature(hot("thermal-release", c.inUse), c.hold), c.want, c.why)
		})
	}
	check(t, ThermalWindow(automatic("thermal-window", "30")), "30", "no record yet")
	check(t, ThermalWindow(automatic("thermal-window", "")), "", "could not be read")
}

func TestMemoryChannel(t *testing.T) {
	check(t, MemoryChannel(automatic("memory-channel", "auto")), "auto", "each start")
	s := automatic("memory-channel", "off")
	s.Record.Pin = "owner-set"
	check(t, MemoryChannel(s), "auto", "The owner's own value stays.")
	s.Record.Effective = store.SettingDecisionValue{}
	check(t, MemoryChannel(s), "", "could not be read")
}

func TestMarshalChoice(t *testing.T) {
	opus, sonnet := strong("opus", "high"), strong("sonnet", "high")
	marked := with(opus, byDefault)
	for name, c := range map[string]struct {
		inUse     string
		provider  Reading[string]
		catalog   Catalog
		want, why string
	}{
		"nothing chosen":      {marshalDefault, read("claude"), offers(sonnet, marked), "opus", "opus: synthetic origin; it is strong"},
		"chosen":              {"sonnet", read("claude"), offers(with(sonnet, inUse), marked), "sonnet", "the model in use"},
		"chosen, at its end":  {"sonnet", read("claude"), offers(with(with(sonnet, inUse), full), marked), "opus", "is at its limit"},
		"no longer offered":   {"old", read("codex"), offers(marked), "opus", "not one that the provider offers"},
		"models unread":       {marshalDefault, read("claude"), Catalog{SignedIn: read(true)}, "", "models of this provider are not known"},
		"nobody is the pick":  {marshalDefault, Reading[string]{}, offers(marked), "", "which provider runs"},
		"takes no such value": {marshalDefault, read("agy"), offers(marked), "", "takes no such choice on agy"},
	} {
		t.Run(name, func(t *testing.T) {
			d := MarshalModel(automatic("marshal-model", c.inUse), MarshalChat{Provider: c.provider, ModelFrom: "synthetic origin"}, c.catalog)
			check(t, d, c.want, c.why)
			if d.Effective != value(c.inUse) || d.Rule != "marshal.model" || !slices.ContainsFunc(d.Inputs, func(in store.SettingDecisionInput) bool { return in.Name == "marshal-provider" }) {
				t.Errorf("record %+v", d)
			}
		})
	}
	// "Nothing chosen" is written as the settings write it, and is no change.
	s := automatic("marshal-effort", marshalDefault)
	s.Record.Pin = "owner-kept"
	d := MarshalEffort(s, MarshalChat{Provider: read("codex")}, offers(marked))
	check(t, d, marshalDefault, "provider chooses")
	if d.Effect != settingscatalog.EffectSame || d.Pin != "owner-kept" || strings.Contains(d.Why, "own value stays") {
		t.Errorf("record %+v", d)
	}
	check(t, MarshalEffort(automatic("marshal-effort", "high"), MarshalChat{Provider: read("codex")}, offers(marked)), "high", "takes the effort")
	s = automatic("marshal-effort", "max")
	s.Record.Pin = "owner-set"
	check(t, MarshalEffort(s, MarshalChat{Provider: read("codex")}, offers(marked)), marshalDefault, "The owner's own value stays.")
}

// The reason says what the chat really starts with, and from where.
func TestMarshalChoiceNamesTheStart(t *testing.T) {
	c := offers(with(strong("m", "high"), byDefault))
	chat := MarshalChat{Provider: read("codex"), Effort: "high", EffortFrom: "synthetic origin"}
	check(t, MarshalModel(automatic("marshal-model", marshalDefault), chat, c), "m", "m: the provider's default")
	check(t, MarshalEffort(automatic("marshal-effort", marshalDefault), chat, c), marshalDefault, "No effort is set, so the chat starts with high, synthetic origin.")
	check(t, MarshalEffort(automatic("marshal-effort", "max"), chat, c), marshalDefault, "does not list the effort in use. Without one, the chat starts with high")
	check(t, MarshalEffort(automatic("marshal-effort", "high"), chat, c), "high", "takes the effort in use")
}

// "Off", as the settings save it, is no limit at all.
func TestWorkerStallSwitchedOff(t *testing.T) {
	settings, err := settingscatalog.Apply(marshal.DefaultSettings(), "worker-stall-minutes", "off")
	if settingscatalog.EditionLabel == "governed" {
		if err == nil {
			t.Fatal("the governed edition lets it be switched off")
		}
		return
	}
	if err != nil {
		t.Fatal(err)
	}
	d := WorkerStall(registered(t, "worker-stall-minutes", settings), Silence{read(30), read(4)})
	check(t, d, "10", "twice that")
	if d.Effect != settingscatalog.EffectStronger || d.Effective != value("0") {
		t.Errorf("record %+v", d)
	}
}

func TestUnmeasured(t *testing.T) {
	for key := range unmeasured {
		r, ok := settingscatalog.Registered(key)
		if !ok {
			t.Fatalf("%s is not a setting", key)
		}
		s := automatic(key, "7")
		s.Policy = r.Policy
		want := unmeasured[key]
		if r.Policy.Decider == settingscatalog.DeciderFixed {
			want = "edition fixes"
		}
		d := Unmeasured(s)
		check(t, d, "", want)
		if d.Effective != value("7") {
			t.Errorf("%s lost the value in use", key)
		}
	}
	check(t, Unmeasured(automatic("synthetic", "7")), "", "not measured yet")
}

// checkRules runs every rule of this file on one setting.
func checkRules(s Setting) []store.SettingDecision {
	return []store.SettingDecision{
		ReviewProvider(s, allProviders(50)), FinalProvider(s, allProviders(50)), ReworkLimit(s),
		WorkerStall(s, Silence{read(30), read(4)}), HoldTemperature(s, read(95)), ReleaseTemperature(s, read(85)),
		ThermalWindow(s), MemoryChannel(s), Unmeasured(s),
		MarshalModel(s, MarshalChat{Provider: read("codex")}, offers(with(strong("m", "high"), byDefault))),
		MarshalEffort(s, MarshalChat{Provider: read("codex")}, offers(with(strong("m", "high"), byDefault))),
	}
}

func TestChecksOnlyWhereMarshalMayChoose(t *testing.T) {
	for decider, why := range map[settingscatalog.Decider]string{
		settingscatalog.DeciderFixed: "edition fixes", settingscatalog.DeciderOwner: "not Marshal's to choose", "": "not Marshal's to choose",
	} {
		s := automatic("synthetic", "12")
		s.Policy.Decider = decider
		for _, d := range checkRules(s) {
			check(t, d, "", why)
		}
	}
}

// No limit that these rules choose is weaker than the one in use.
func TestChecksNeverWeaken(t *testing.T) {
	for n := range 130 {
		for m := range 130 {
			for _, d := range []store.SettingDecision{
				ReworkLimit(limited("rework-limit", strconv.Itoa(n), settingscatalog.ZeroNone)),
				WorkerStall(limited("worker-stall-minutes", strconv.Itoa(n), settingscatalog.ZeroDisabled), Silence{read(30), read(m)}),
				HoldTemperature(limited("thermal-trigger", strconv.Itoa(n), ""), read(m)),
				ReleaseTemperature(limited("thermal-release", strconv.Itoa(n), ""), read(m)),
			} {
				if d.Proposed.State == store.SettingValueSet && !d.Effect.KeepsProtection() {
					t.Fatalf("%s in use %d, reading %d: %+v", d.Key, n, m, d)
				}
			}
		}
	}
}

// The log takes a record of every rule, for the settings as they really are.
func TestChecksInTheLog(t *testing.T) {
	log := openLog(t)
	settings := marshal.DefaultSettings()
	for _, r := range settingscatalog.Registry() {
		if !r.Policy.Decider.Automatic() {
			continue
		}
		s := automatic(r.Key, "12")
		s.Policy = r.Policy
		if r.Place == settingscatalog.PlaceProject {
			s = registered(t, r.Key, settings)
		}
		if r.Place == settingscatalog.PlaceUser {
			s.Record.Scope = "user"
		}
		for _, d := range checkRules(s) {
			recorded(t, log, d, true)
			recorded(t, log, d, false)
		}
	}
}

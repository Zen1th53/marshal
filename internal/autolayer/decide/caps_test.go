package decide

import (
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"path/filepath"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/Zen1th53/marshal/internal/marshal"
	"github.com/Zen1th53/marshal/internal/settingscatalog"
	"github.com/Zen1th53/marshal/internal/store"
)

const gib = uint64(1) << 30

var now = time.Date(2026, 3, 4, 5, 6, 7, 0, time.UTC)

func read[T any](v T) Reading[T] {
	return Reading[T]{Value: v, Known: true, Source: "synthetic", At: now}
}

func stale[T any](v T) Reading[T] {
	r := read(v)
	r.Stale = true
	return r
}

// automatic is a setting that Marshal may choose, in either edition.
func automatic(key, effective string) Setting {
	one := int64(1)
	s := Setting{Policy: settingscatalog.Policy{Decider: settingscatalog.DeciderAutoOwner}}
	if strings.HasSuffix(key, "-limit") || key == "global-cap" {
		s.Policy.Range.Min, s.Policy.Zero, s.Policy.Weaker = &one, settingscatalog.ZeroReset, settingscatalog.HigherWeaker
	}
	s.Record = store.SettingDecision{
		HostEpoch: "epoch-1", At: now, Mode: marshal.WorkModeAuto, Scope: "project", Key: key,
		Stored:    store.SettingDecisionValue{State: store.SettingValueUnset},
		Effective: value(effective),
	}
	return s
}

func look(before time.Duration, cpus int, memory uint64) Machine {
	return Machine{At: now.Add(-before), CPUs: read(cpus), FreeMemory: read(memory), Critical: read(false)}
}

// steady is a computer that did not change for the whole window.
func steady(cpus int, memory uint64) []Machine {
	return []Machine{look(MachineWindow, cpus, memory), look(0, cpus, memory)}
}

func pressed(looks ...Machine) []Machine {
	for i := range looks {
		looks[i].Critical = read(true)
	}
	return looks
}

// check compares the choice; "" means that there is none.
func check(t *testing.T, d store.SettingDecision, want, why string) {
	t.Helper()
	proposed := value(want)
	if want == "" {
		proposed = store.SettingDecisionValue{}
	}
	if d.Proposed != proposed {
		t.Errorf("chose %+v, want %+v (%s)", d.Proposed, proposed, d.Why)
	}
	if !strings.Contains(d.Why, why) {
		t.Errorf("reason %q does not say %q", d.Why, why)
	}
	if want == "" && d.Effect != settingscatalog.EffectUnknown {
		t.Errorf("no choice, but effect %q", d.Effect)
	}
	if d.Outcome != store.SettingDecisionObserved {
		t.Errorf("outcome %q", d.Outcome)
	}
}

func TestGlobalCap(t *testing.T) {
	noMemory, noCPU, oldMemory, noPressure, late := steady(8, 32*gib), steady(8, 32*gib), steady(8, 32*gib), steady(8, 32*gib), steady(8, 32*gib)
	for i := range 2 {
		noMemory[i].FreeMemory = Reading[uint64]{}
		noCPU[i].CPUs = Reading[int]{}
		oldMemory[i].FreeMemory = stale(32 * gib)
		noPressure[i].Critical = Reading[bool]{}
		late[i].At = late[i].At.Add(-machineMaxAge - time.Second)
	}
	gap := append(steady(8, 32*gib), look(MachineWindow/2, 8, 0))
	for name, c := range map[string]struct {
		inUse string
		looks []Machine
		want  string
		why   string
	}{
		"half the processors":          {"12", steady(16, 64*gib), "8", "16 processors and 64.0 GiB of free memory allow this many"},
		"memory is short":              {"12", steady(16, 9*gib), "4", "9.0 GiB"},
		"never above twelve":           {"40", steady(64, 512*gib), "12", ""},
		"never above the limit in use": {"4", steady(16, 64*gib), "4", "raising it is the owner's choice"},
		"at least one":                 {"12", steady(1, gib/2), "1", "1 worker:"},
		"huge memory":                  {"12", steady(8, 1<<63), "4", ""},
		"lasting pressure":             {"12", pressed(steady(16, 64*gib)...), "1", "under critical pressure"},
		"pressure not known":           {"12", noPressure, "4", ""},
		"a failed look between":        {"12", gap, "4", ""},
		"any order":                    {"12", []Machine{look(0, 8, 32*gib), look(MachineWindow, 8, 32*gib)}, "4", ""},
		"no looks":                     {"12", nil, "", "not known"},
		"no memory":                    {"12", noMemory, "", "not known"},
		"no processors":                {"12", noCPU, "", "not known"},
		"old memory":                   {"12", oldMemory, "", "not known"},
		"looks too old":                {"12", late, "", "not known"},
		"one look":                     {"12", steady(8, 32*gib)[1:], "", "long enough"},
		"limit not readable":           {"many", steady(8, 32*gib), "", "could not be read"},
	} {
		t.Run(name, func(t *testing.T) {
			d := GlobalCap(automatic("global-cap", c.inUse), c.looks)
			check(t, d, c.want, c.why)
			if c.want != "" && !d.Effect.KeepsProtection() {
				t.Errorf("effect %q weakens the limit", d.Effect)
			}
		})
	}
}

// The free memory is what the running workers left, so it is room for more
// workers and not for all of them.
func TestGlobalCapCountsRunningWorkers(t *testing.T) {
	beside := func(free uint64, workers Reading[int]) []Machine {
		looks := steady(16, free)
		for i := range looks {
			looks[i].Workers = workers
		}
		return looks
	}
	s := automatic("global-cap", "12")
	// 12 GiB for workers of 2 GiB each: six, however many of them run already.
	for running := range 7 {
		d := GlobalCap(s, beside(uint64(12-2*running)*gib+1, read(running)))
		check(t, d, "6", "allow this many")
		if running > 0 {
			check(t, d, "6", "beside "+workers(running)+" already running")
		}
		if strings.Contains(d.Why, "not known") {
			t.Errorf("%d running: %s", running, d.Why)
		}
	}
	for name, c := range map[string]struct {
		inUse string
		looks []Machine
		want  string
		why   string
	}{
		"half the processors still":  {"12", beside(32*gib, read(5)), "8", ""},
		"never above the one in use": {"4", beside(4*gib, read(9)), "4", "owner's choice"},
		"more than twelve run":       {"20", beside(gib, read(40)), "8", ""},
		"pressure":                   {"12", pressed(beside(4*gib, read(5))...), "1", "critical"},
		"count not known":            {"12", beside(4*gib, Reading[int]{}), "2", "not known how many workers run now"},
		"count too old":              {"12", beside(4*gib, stale(5)), "2", "not known how many workers run now"},
		"a count below zero":         {"12", beside(4*gib, read(-3)), "2", ""},
	} {
		t.Run(name, func(t *testing.T) {
			check(t, GlobalCap(automatic("global-cap", c.inUse), c.looks), c.want, c.why)
		})
	}
	// The count plays no part when the memory does not decide.
	if d := GlobalCap(s, beside(64*gib, Reading[int]{})); strings.Contains(d.Why, "not known") {
		t.Error(d.Why)
	}
}

// A short peak changes nothing; a lasting change does, in both directions.
func TestGlobalCapIsSteady(t *testing.T) {
	s := automatic("global-cap", "12")
	first := GlobalCap(s, steady(16, 64*gib))
	check(t, first, "8", "")
	s.Previous = first

	peak := append(steady(16, 64*gib), pressed(look(0, 16, 64*gib))...)
	check(t, GlobalCap(s, peak), "8", "allow 1 now")
	low := GlobalCap(s, pressed(steady(16, 64*gib)...))
	check(t, low, "1", "")

	s.Previous = low
	calm := append(pressed(look(MachineWindow, 16, 64*gib)), look(0, 16, 64*gib))
	check(t, GlobalCap(s, calm), "1", "allow 8 now")
	check(t, GlobalCap(s, steady(16, 64*gib)), "8", "")

	// The choice of another rule version or for another limit does not count.
	s.Previous.RuleVersion = "0"
	check(t, GlobalCap(s, append(steady(16, 64*gib), look(MachineWindow/2, 16, 12*gib))), "6", "")
}

// A record of an earlier choice may be passed in again; none of it is kept. A
// look from the future, as after a clock change, does not count.
func TestGlobalCapStartsClean(t *testing.T) {
	s := automatic("global-cap", "12")
	s.Record = GlobalCap(s, steady(8, 32*gib))
	d := GlobalCap(s, []Machine{look(0, 8, 32*gib), look(-MachineWindow, 8, 32*gib)})
	check(t, d, "", "long enough")
}

func TestClaudeCap(t *testing.T) {
	for name, c := range map[string]struct {
		inUse string
		all   Reading[int]
		want  string
		why   string
	}{
		"stays":              {"2", read(12), "2", "owner's choice"},
		"follows all":        {"6", read(3), "3", "all workers"},
		"all not known":      {"2", Reading[int]{}, "", "not known"},
		"all stale":          {"2", stale(12), "", "not known"},
		"all is no limit":    {"2", read(0), "", "not known"},
		"limit not readable": {"", read(12), "", "could not be read"},
	} {
		t.Run(name, func(t *testing.T) {
			d := ClaudeCap(automatic("claude-limit", c.inUse), c.all)
			check(t, d, c.want, c.why)
			if c.want != "" && !d.Effect.KeepsProtection() {
				t.Errorf("effect %q weakens the limit", d.Effect)
			}
		})
	}
}

func TestProviderCap(t *testing.T) {
	for name, c := range map[string]struct {
		inUse  string
		all    Reading[int]
		paused Reading[bool]
		want   string
		why    string
	}{
		"stays":            {"4", read(12), read(false), "4", "limit in use"},
		"owner's higher":   {"8", read(12), read(false), "8", "limit in use"},
		"follows all":      {"4", read(2), read(false), "2", "all workers"},
		"paused":           {"4", read(12), read(true), "1", "starts nothing"},
		"pause not known":  {"4", read(12), Reading[bool]{}, "", "not known"},
		"pause stale":      {"4", read(12), stale(true), "", "not known"},
		"all not known":    {"4", Reading[int]{}, read(true), "", "not known"},
		"limit unreadable": {"-1", read(12), read(false), "", "could not be read"},
	} {
		t.Run(name, func(t *testing.T) {
			for _, key := range []string{"codex-limit", "agy-limit", "opencode-limit"} {
				d := ProviderCap(automatic(key, c.inUse), c.all, c.paused)
				check(t, d, c.want, c.why)
				if c.want != "" && !d.Effect.KeepsProtection() {
					t.Errorf("effect %q weakens the limit", d.Effect)
				}
			}
		})
	}
}

// No cap, whatever the facts, is above the value in use or below one.
func TestCapsNeverRaise(t *testing.T) {
	for inUse := 1; inUse <= 20; inUse++ {
		for _, cpus := range []int{1, 7, 28, 200} {
			for _, memory := range []uint64{1, 5 * gib, 40 * gib, 900 * gib} {
				for _, all := range []int{1, 5, 30} {
					text := strconv.Itoa(inUse)
					for _, d := range []store.SettingDecision{
						GlobalCap(automatic("global-cap", text), steady(cpus, memory)),
						ClaudeCap(automatic("claude-limit", text), read(all)),
						ProviderCap(automatic("codex-limit", text), read(all), read(false)),
						ProviderCap(automatic("codex-limit", text), read(all), read(true)),
					} {
						n, ok := number(d.Proposed)
						if !ok || n > inUse || !d.Effect.KeepsProtection() {
							t.Fatalf("%s: %d in use, chose %+v (%s)", d.Rule, inUse, d.Proposed, d.Effect)
						}
					}
				}
			}
		}
	}
}

func TestOwnersLimitStays(t *testing.T) {
	s := automatic("global-cap", "10")
	s.Record.Pin = "project-setting"
	d := GlobalCap(s, steady(8, 32*gib))
	check(t, d, "4", "The owner's own value stays.")
	if d.Pin != "project-setting" || d.Effective != value("10") {
		t.Errorf("the owner's value is not in the record: %+v", d)
	}
	s.Record.Effective = value("4")
	if d := GlobalCap(s, steady(8, 32*gib)); strings.Contains(d.Why, "stays") {
		t.Errorf("same value, but %q", d.Why)
	}
}

// Nothing is chosen for a setting that an edition fixes or the owner keeps.
func TestCapsOnlyWhereMarshalMayChoose(t *testing.T) {
	for decider, why := range map[settingscatalog.Decider]string{
		settingscatalog.DeciderFixed: "edition fixes",
		settingscatalog.DeciderOwner: "not Marshal's to choose",
		"":                           "not Marshal's to choose",
	} {
		s := automatic("global-cap", "12")
		s.Policy.Decider = decider
		check(t, GlobalCap(s, steady(8, 32*gib)), "", why)
		check(t, ClaudeCap(s, read(12)), "", why)
		check(t, ProviderCap(s, read(12), read(true)), "", why)
	}
}

// registered is a setting as this edition really describes it.
func registered(t *testing.T, key string, settings marshal.Settings) Setting {
	t.Helper()
	r, ok := settingscatalog.Registered(key)
	if !ok {
		t.Fatalf("%s is not registered", key)
	}
	stored, err := settingscatalog.Get(settings, key)
	if err != nil {
		t.Fatal(err)
	}
	s := automatic(key, settingscatalog.Effective(settings, key))
	s.Policy = r.Policy
	if stored != "" {
		s.Record.Stored = value(stored)
	}
	if s.Record.Effective.Text == "" {
		s.Record.Effective = store.SettingDecisionValue{State: store.SettingValueUnset}
	}
	return s
}

func capDecisions(t *testing.T, settings marshal.Settings) []store.SettingDecision {
	t.Helper()
	out := []store.SettingDecision{
		GlobalCap(registered(t, "global-cap", settings), steady(8, 32*gib)),
		ClaudeCap(registered(t, "claude-limit", settings), read(12)),
	}
	for _, key := range []string{"codex-limit", "agy-limit", "opencode-limit"} {
		out = append(out, ProviderCap(registered(t, key, settings), read(12), read(true)))
	}
	return out
}

func TestCapsWithTheRealSettings(t *testing.T) {
	for _, d := range capDecisions(t, marshal.DefaultSettings()) {
		if settingscatalog.EditionLabel == "governed" {
			check(t, d, "", "edition fixes")
			continue
		}
		want := map[string]string{"global-cap": "4", "claude-limit": "2"}[d.Key]
		if want == "" {
			want = "1"
		}
		check(t, d, want, "")
		if !d.Effect.KeepsProtection() {
			t.Errorf("%s: effect %q", d.Key, d.Effect)
		}
	}
}

func openLog(t *testing.T) *store.Store {
	t.Helper()
	s, err := store.Open(t.Context(), filepath.Join(t.TempDir(), "state.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { s.Close() })
	if err := s.Migrate(t.Context()); err != nil {
		t.Fatal(err)
	}
	return s
}

func recorded(t *testing.T, log *store.Store, d store.SettingDecision, want bool) store.SettingDecision {
	t.Helper()
	got, wrote, err := log.RecordSettingDecision(t.Context(), "p", d)
	if err != nil {
		t.Fatalf("the log refused %+v: %v", d, err)
	}
	if wrote != want {
		t.Fatalf("%s: written = %v, want %v: %+v", d.Key, wrote, want, d)
	}
	return got
}

// The log takes every record, and small movements add none.
func TestCapsInTheLog(t *testing.T) {
	log := openLog(t)
	for _, d := range capDecisions(t, marshal.DefaultSettings()) {
		recorded(t, log, d, true)
		recorded(t, log, d, false)
	}
	s := automatic("global-cap", "12")
	recorded(t, log, GlobalCap(s, nil), true)
	s.Previous = recorded(t, log, GlobalCap(s, steady(28, 16*gib)), true)
	for i := range 50 {
		s.Record.At = now.Add(time.Duration(i) * time.Minute)
		looks := []Machine{look(MachineWindow, 28, 15*gib), look(MachineWindow/2, 28, 17*gib+uint64(i%7)*gib), look(0, 28, 14*gib+uint64(i%5)*gib)}
		for j := range looks {
			looks[j].At = looks[j].At.Add(time.Duration(i) * time.Minute)
		}
		recorded(t, log, GlobalCap(s, looks), false)
	}
}

func TestSameFactsSameRecord(t *testing.T) {
	looks := []Machine{look(0, 8, 32*gib), look(MachineWindow, 8, 32*gib)}
	given := slices.Clone(looks)
	a := GlobalCap(automatic("global-cap", "12"), looks)
	if b := GlobalCap(automatic("global-cap", "12"), looks); !reflect.DeepEqual(a, b) {
		t.Errorf("%+v and %+v", a, b)
	}
	if !reflect.DeepEqual(looks, given) {
		t.Error("the caller's readings were changed")
	}
}

// The rules can only think: no clock, files, processes or network, and nothing of
// the store but the shape of a record.
func TestRulesOnlyDecide(t *testing.T) {
	const module = "github.com/Zen1th53/marshal/internal/"
	safe := []string{"cmp", "fmt", "slices", "strconv", "strings", "time", module + "settingscatalog", module + "store"}
	allowed := map[string][]string{
		"fmt":             {"Sprint", "Sprintf"},
		"time":            {"Minute", "RFC3339", "Time"},
		"settingscatalog": {"DeciderFixed", "EffectUnknown", "Policy", "PolicyValue", "UnsetValue"},
		"store": {"SettingDecision", "SettingDecisionInput", "SettingDecisionObserved", "SettingDecisionRejected",
			"SettingDecisionValue", "SettingValueSet", "SettingValueUnset"},
	}
	files, err := filepath.Glob("*.go")
	if err != nil || len(files) == 0 {
		t.Fatal(files, err)
	}
	for _, name := range files {
		if strings.HasSuffix(name, "_test.go") {
			continue
		}
		file, err := parser.ParseFile(token.NewFileSet(), name, nil, parser.SkipObjectResolution)
		if err != nil {
			t.Fatal(err)
		}
		for _, spec := range file.Imports {
			if path, _ := strconv.Unquote(spec.Path.Value); spec.Name != nil || !slices.Contains(safe, path) {
				t.Errorf("%s imports %s", name, fmt.Sprint(spec.Path.Value))
			}
		}
		ast.Inspect(file, func(n ast.Node) bool {
			if selector, ok := n.(*ast.SelectorExpr); ok {
				if pkg, ok := selector.X.(*ast.Ident); ok && allowed[pkg.Name] != nil && !slices.Contains(allowed[pkg.Name], selector.Sel.Name) {
					t.Errorf("%s uses %s.%s", name, pkg.Name, selector.Sel.Name)
				}
			}
			return true
		})
	}
}

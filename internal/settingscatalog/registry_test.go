package settingscatalog

import (
	"encoding/json"
	"go/ast"
	"go/parser"
	"go/token"
	"maps"
	"os"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/Zen1th53/marshal/internal/marshal"
)

func registryByKey(t *testing.T) map[string]Registration {
	t.Helper()
	out := map[string]Registration{}
	for _, r := range Registry() {
		if _, twice := out[r.Key]; twice {
			t.Errorf("%s is registered twice", r.Key)
		}
		if Canonical(r.Key) != r.Key {
			t.Errorf("%s is registered under an alias of %s", r.Key, Canonical(r.Key))
		}
		out[r.Key] = r
	}
	return out
}

func keysAt(rows map[string]Registration, places ...Place) []string {
	var out []string
	for key, r := range rows {
		if slices.Contains(places, r.Place) {
			out = append(out, key)
		}
	}
	slices.Sort(out)
	return out
}

func TestEverySettingHasOneDecider(t *testing.T) {
	rows := registryByKey(t)
	for key, r := range rows {
		switch r.Policy.Decider {
		case DeciderAuto, DeciderAutoOwner, DeciderOwner, DeciderFixed, DeciderInternal:
		default:
			t.Errorf("%s has no decider: %q", key, r.Policy.Decider)
		}
		if (r.Place == PlaceStored) != (r.Policy.Decider == DeciderInternal) {
			t.Errorf("%s: only stored values that are not shown are internal", key)
		}
	}

	var catalogue []string
	for _, d := range Catalogue() {
		catalogue = append(catalogue, d.Key)
		r := rows[d.Key]
		if !reflect.DeepEqual(d.Policy, r.Policy) {
			t.Errorf("%s: the catalogue and the registry disagree", d.Key)
		}
		// A row is fixed exactly when this edition locks it.
		if (d.LockReason != "") != (d.Policy.Decider == DeciderFixed) {
			t.Errorf("%s: lock %q, decider %q", d.Key, d.LockReason, d.Policy.Decider)
		}
		if d.OwnerOnly && d.Policy.Decider.Automatic() {
			t.Errorf("%s is the owner's alone, but its decider is %q", d.Key, d.Policy.Decider)
		}
	}
	slices.Sort(catalogue)
	if got := keysAt(rows, PlaceProject); !slices.Equal(got, catalogue) {
		t.Errorf("registered project settings:\n%v\ncatalogue:\n%v", got, catalogue)
	}
	for _, row := range PolicyRows() {
		if r := rows[row.Key]; r.Place != PlaceShown || r.Policy.Decider != DeciderFixed {
			t.Errorf("policy row %s is registered as %+v", row.Key, r)
		}
	}
}

// The safety limits and check switches are never open to an automatic choice.
func TestProtectionsBelongToTheOwner(t *testing.T) {
	for _, key := range []string{
		"work-mode", "acceptance-mode", "control", "cross-review", "design-review", "architecture-conformance",
		"infra-retry-limit", "fresh-session-retry-limit", "verification-timeout-seconds",
		WorkerTestCommandKey, WorkerCommandsKey, WorkerDirsKey,
		"codex-enabled", "claude-enabled", "agy-enabled", "opencode-enabled",
		"thermal-enabled", CodexHomeKey, CrashReportsKey, ReadClaudeLimitsKey, ClaudeChatServicesKey, "telemetry", "session-import",
		ClaudeAdapterKey, CodexAdapterKey, ClaudeAdapterUpdatesKey, CodexAdapterUpdatesKey,
		ConsolePreferenceKey,
	} {
		r, ok := Registered(key)
		if !ok {
			if EditionLabel == "governed" {
				continue // checked against the catalogue above
			}
			t.Errorf("%s is not registered", key)
		}
		if adapterSwitchGone(key) {
			if r.Policy.Decider != DeciderInternal {
				t.Errorf("%s has no effect here, but its decider is %q", key, r.Policy.Decider)
			}
			continue
		}
		if r.Policy.Decider != DeciderOwner && r.Policy.Decider != DeciderFixed {
			t.Errorf("%s: decider %q", key, r.Policy.Decider)
		}
	}
}

// settingLeaves returns the paths of the stored fields of v. A budget is one
// field: it is ignored as a whole.
func settingLeaves(v reflect.Type, index []int, path string, visit func(path string, index []int)) {
	for i := range v.NumField() {
		f := v.Field(i)
		at := append(slices.Clone(index), i)
		name := path
		if !f.Anonymous {
			name = strings.TrimPrefix(path+"."+f.Name, ".")
		}
		if f.Type.Kind() == reflect.Struct && f.Type != reflect.TypeFor[marshal.Budget]() {
			settingLeaves(f.Type, at, name, visit)
			continue
		}
		visit(name, at)
	}
}

// Every stored field is changed on its own. The settings that then read
// differently must be the ones named here, so a new field fails until it is
// registered.
func TestEveryStoredFieldIsRegistered(t *testing.T) {
	type sample struct {
		value any
		keys  []string
	}
	samples := map[string]sample{
		"WorkMode":                   {marshal.WorkModeManual, []string{"work-mode"}},
		"WorkerStallMinutes":         {7, []string{"worker-stall-minutes"}},
		"WorkerStallOff":             {true, []string{"worker-stall-minutes"}},
		"ManualBuildMinutes":         {7, []string{"manual-build-minutes"}},
		"AcceptanceMode":             {marshal.AcceptUser, []string{"acceptance-mode"}},
		"ReworkLimit":                {7, []string{"rework-limit"}},
		"Budget":                     {marshal.Budget{}, []string{"budget"}},
		"Control":                    {marshal.ControlStrict, []string{"control"}},
		"ReviewPolicy.FinalProvider": {"claude", []string{"final-provider"}},
		"ReviewPolicy.FinalModel":    {marshal.FinalModelPolicy("other"), []string{"final-model"}},
		"ReviewPolicy.CrossReview":   {marshal.CrossReviewOff, []string{"cross-review"}},
		"ReviewPolicy.Design":        {marshal.DesignReviewRequired, []string{"design-review"}},
		"ReviewPolicy.Conformance":   {marshal.ConformanceWarn, []string{"architecture-conformance"}},
		"ReviewProvider":             {"claude", []string{"review-provider"}},
		"DisabledProviders":          {"agy,claude,codex,opencode", []string{"agy-enabled", "claude-enabled", "codex-enabled", "opencode-enabled"}},
		"MarshalModel":               {"sample", []string{MarshalModelKey}},
		"MarshalEffort":              {"high", []string{MarshalEffortKey}},
		"MarshalModelProvider":       {"claude", []string{"marshal-model-provider"}},
		"WorkerModels":               {"", []string{"agy-worker-model", "claude-worker-model", "codex-worker-model", "opencode-worker-model"}},
		"WorkerEfforts":              {"", []string{"agy-worker-effort", "claude-worker-effort", "codex-worker-effort", "opencode-worker-effort"}},
		// The governed edition stores these three without using them.
		"WorkerAllowCommands": {"make", []string{WorkerCommandsKey}},
		"WorkerReadDirs":      {"/tmp", []string{WorkerDirsKey}},
		"WorkerTestCommand":   {"make", []string{WorkerTestCommandKey}},
	}
	seven := 7
	if EditionLabel == "default" {
		for field, key := range map[string]string{"Codex": "codex-limit", "Claude": "claude-limit", "Agy": "agy-limit", "OpenCode": "opencode-limit"} {
			samples["ProviderLimits."+field] = sample{7, []string{key}}
		}
		for field, key := range map[string]string{
			"GlobalCap": "global-cap", "FailoverOrder": "failover-order",
			"InfraRetryLimit": "infra-retry-limit", "InfraFailoverStreak": "infra-failover-streak", "InfraCooldownSeconds": "infra-cooldown-seconds",
			"FreshSessionRetryLimit": "fresh-session-retry-limit", "VerificationTimeoutSeconds": "verification-timeout-seconds",
		} {
			var value any = &seven
			switch field {
			case "GlobalCap":
				value = 7
			case "FailoverOrder":
				value = "claude"
			}
			samples[field] = sample{value, []string{key}}
		}
	}

	rows := registryByKey(t)
	readings := func(s marshal.Settings) map[string]string {
		out := map[string]string{}
		for _, d := range Catalogue() {
			out[d.Key] = d.get(s)
		}
		return out
	}
	// The model defaults of all four providers read differently when both lists
	// go from a sample to empty.
	base := marshal.DefaultSettings()
	for _, provider := range []string{"agy", "claude", "codex", "opencode"} {
		if err := base.SetWorkerDefaultModel(provider, "sample"); err != nil {
			t.Fatal(err)
		}
		if err := base.SetWorkerDefaultEffort(provider, "low"); err != nil {
			t.Fatal(err)
		}
	}
	before := readings(base)
	settingLeaves(reflect.TypeFor[marshal.Settings](), nil, "", func(path string, index []int) {
		field, ok := samples[path]
		delete(samples, path)
		if !ok {
			t.Errorf("stored field %s is new: add its setting to the registry and to this test", path)
			return
		}
		var shown []string
		for _, key := range field.keys {
			r, registered := rows[key]
			switch {
			case registered && r.Place == PlaceProject && r.Policy.Decider != DeciderFixed:
				shown = append(shown, key)
			case !registered && !(EditionLabel == "governed" && slices.Contains([]string{WorkerCommandsKey, WorkerDirsKey, WorkerTestCommandKey}, key)):
				t.Errorf("%s belongs to %s, which is not registered", path, key)
			}
		}
		next := base
		reflect.ValueOf(&next).Elem().FieldByIndex(index).Set(reflect.ValueOf(field.value))
		var changed []string
		for key, value := range readings(next) {
			// A fixed row may still show a stored value that has no effect.
			if value != before[key] && rows[key].Policy.Decider != DeciderFixed {
				changed = append(changed, key)
			}
		}
		slices.Sort(changed)
		if !slices.Equal(changed, shown) {
			t.Errorf("field %s changes %v, registered as %v", path, changed, shown)
		}
	})
	if len(samples) != 0 {
		t.Errorf("fields that are no longer stored: %v", slices.Sorted(maps.Keys(samples)))
	}
}

// preferenceKeys reads the keys that preferenceDefault knows from its source, so
// that a new preference cannot be missed.
func preferenceKeys(t *testing.T) []string {
	t.Helper()
	names := map[string]string{"CrashReportsKey": CrashReportsKey, "ConsolePreferenceKey": ConsolePreferenceKey, "ReadClaudeLimitsKey": ReadClaudeLimitsKey, "ClaudeChatServicesKey": ClaudeChatServicesKey,
		"ClaudeAdapterKey": ClaudeAdapterKey, "CodexAdapterKey": CodexAdapterKey, "ClaudeAdapterUpdatesKey": ClaudeAdapterUpdatesKey, "CodexAdapterUpdatesKey": CodexAdapterUpdatesKey}
	file, err := parser.ParseFile(token.NewFileSet(), "preferences.go", nil, 0)
	if err != nil {
		t.Fatal(err)
	}
	var keys []string
	for _, decl := range file.Decls {
		fn, ok := decl.(*ast.FuncDecl)
		if !ok || fn.Name.Name != "preferenceDefault" {
			continue
		}
		ast.Inspect(fn, func(n ast.Node) bool {
			clause, ok := n.(*ast.CaseClause)
			if !ok {
				return true
			}
			for _, e := range clause.List {
				switch e := e.(type) {
				case *ast.BasicLit:
					key, err := strconv.Unquote(e.Value)
					if err != nil {
						t.Fatal(err)
					}
					keys = append(keys, key)
				case *ast.Ident:
					if names[e.Name] == "" {
						t.Fatalf("preference constant %s is new: add it to this test and to the registry", e.Name)
					}
					keys = append(keys, names[e.Name])
				}
			}
			return true
		})
	}
	if len(keys) == 0 {
		t.Fatal("no preference found")
	}
	return keys
}

func TestEveryPreferenceIsRegistered(t *testing.T) {
	rows := registryByKey(t)
	want := append(preferenceKeys(t), CodexHomeKey) // kept as one record per home
	want = slices.DeleteFunc(want, adapterSwitchGone)
	slices.Sort(want)
	if got := keysAt(rows, PlaceUser, PlaceConsole, PlaceProjectFile); !slices.Equal(got, want) {
		t.Errorf("registered preferences:\n%v\nknown preferences:\n%v", got, want)
	}
	var user []string
	for _, row := range UserRows(Preferences{}, func(string) string { return "" }) {
		user = append(user, row.Key)
		if p := rows[row.Key].Policy; p.Compare(UnsetValue(), p.Stored(row.Value)) != EffectSame {
			t.Errorf("%s: registered default %+v, shown default %q", row.Key, p.Default, row.Value)
		}
	}
	slices.Sort(user)
	if got := keysAt(rows, PlaceUser); !slices.Equal(got, user) {
		t.Errorf("registered user preferences:\n%v\nshown:\n%v", got, user)
	}
}

func TestRegisteredFindsAliases(t *testing.T) {
	for alias, key := range map[string]string{
		"antigravity-limit": "agy-limit", "global-concurrency": "global-cap", "work_mode": "work-mode",
		"codex-home:~/.codex-5": CodexHomeKey, "Rework-Limit": "rework-limit",
	} {
		if r, ok := Registered(alias); !ok || r.Key != key {
			t.Errorf("%s = %q, %v; want %s", alias, r.Key, ok, key)
		}
	}
	r, ok := Registered("no-such-setting")
	if ok || r.Policy.Decider.Automatic() || r.Policy.Decider.OwnerChooses() {
		t.Errorf("an unknown key has a decider: %+v", r)
	}
	changed, _ := Registered("rework-limit")
	*changed.Policy.Range.Min = 99
	if again, _ := Registered("rework-limit"); *again.Policy.Range.Min != 1 {
		t.Error("a caller can change the registry")
	}
}

// The registered default, range and meaning of 0 must describe what the
// catalogue really does.
func TestPoliciesMatchCatalogueBehaviour(t *testing.T) {
	defaults := marshal.DefaultSettings()
	for _, d := range Catalogue() {
		p := d.Policy
		if shown := Effective(defaults, d.Key); p.Default != p.explicit(shown) {
			t.Errorf("%s: default %+v, a new project uses %q", d.Key, p.Default, shown)
		}
		if p.Decider == DeciderFixed {
			continue
		}
		if len(p.Choices) > 0 {
			got, want := slices.Clone(p.Choices), slices.Clone(d.Values)
			for value := range d.LockedValues {
				want = append(want, value)
			}
			slices.Sort(got)
			slices.Sort(want)
			if !slices.Equal(got, want) {
				t.Errorf("%s orders %v, the catalogue takes %v", d.Key, got, want)
			}
		}
		if (d.Kind == "integer") != p.numeric() {
			t.Errorf("%s: kind %s, numeric policy %v", d.Key, d.Kind, p.numeric())
			continue
		}
		if !p.numeric() {
			continue
		}
		takes := func(n int64) bool {
			_, err := Apply(defaults, d.Key, strconv.FormatInt(n, 10))
			return err == nil
		}
		if !takes(*p.Range.Min) || takes(0) != (p.Zero != "") || takes(-1) {
			t.Errorf("%s: range or meaning of 0 differs from what is accepted", d.Key)
		}
		if p.Range.Max != nil && (!takes(*p.Range.Max) || takes(*p.Range.Max+1)) {
			t.Errorf("%s: the highest accepted value is not %d", d.Key, *p.Range.Max)
		}
		if p.Zero == ZeroReset {
			next, err := Apply(defaults, d.Key, "0")
			if err != nil || Effective(next, d.Key) != Effective(defaults, d.Key) {
				t.Errorf("%s: 0 does not restore the default (%v)", d.Key, err)
			}
		}
	}
}

func TestRegisteredEffects(t *testing.T) {
	for _, tc := range []struct {
		key, from, to string
		want          Effect // default edition
	}{
		{"claude-limit", "0", "2", EffectSame},
		{"claude-limit", "1", "0", EffectWeaker},
		{"global-cap", "0", "6", EffectStronger},
		{"rework-limit", "2", "0", EffectStronger},
		{"infra-retry-limit", "", "0", EffectWeaker},
		{"infra-cooldown-seconds", "", "60", EffectWeaker},
		{"infra-failover-streak", "2", "0", EffectWeaker},
		{"verification-timeout-seconds", "", "1800", EffectSame},
		{"verification-timeout-seconds", "900", "0", EffectWeaker},
		{"fresh-session-retry-limit", "", "0", EffectStronger},
		{"worker-stall-minutes", "", "0", EffectWeaker},
		{"cross-review", "", "off", EffectWeaker},
		{"architecture-conformance", "off", "warn", EffectStronger},
		{"design-review", "", "required", EffectStronger},
		{"acceptance-mode", "user", "marshal", EffectWeaker},
		{"control", "", "strict", EffectStronger},
		{"thermal-trigger", "90", "95", EffectWeaker},
		{"thermal-enabled", "on", "off", EffectWeaker},
		{"thermal-window", "30", "10", EffectIncomparable},
		{MarshalModelKey, "", "sample", EffectIncomparable},
		// Clearing or changing a grant or a command is never known to be safe.
		{WorkerCommandsKey, "make, go", "make", EffectIncomparable},
		{WorkerCommandsKey, "make", "", EffectUnknown},
		{WorkerDirsKey, "", "/tmp", EffectUnknown},
		{WorkerTestCommandKey, "make", "", EffectUnknown},
	} {
		r, ok := Registered(tc.key)
		if !ok || r.Policy.Decider == DeciderFixed {
			if EditionLabel != "governed" {
				t.Errorf("%s cannot be compared", tc.key)
			}
			continue
		}
		if got := r.Policy.Compare(r.Policy.Stored(tc.from), r.Policy.Stored(tc.to)); got != tc.want {
			t.Errorf("%s %q to %q = %q, want %q", tc.key, tc.from, tc.to, got, tc.want)
		}
	}
}

// Clients read the catalogue as JSON; the registry must not appear there.
func TestPolicyIsNotInTheJSON(t *testing.T) {
	for _, v := range []any{Descriptor{}, Row{}} {
		data, err := json.Marshal(v)
		if err != nil {
			t.Fatal(err)
		}
		if s := strings.ToLower(string(data)); strings.Contains(s, "policy") || strings.Contains(s, "decider") {
			t.Errorf("%T: %s", v, data)
		}
	}
}

// The documentation names every setting of the default edition with its decider.
func TestDocsNameWhoDecides(t *testing.T) {
	if EditionLabel != "default" {
		t.Skip("the page lists the default edition")
	}
	data, err := os.ReadFile("../../docs/configuration.md")
	if err != nil {
		t.Fatal(err)
	}
	_, section, found := strings.Cut(string(data), "### Who Decides a Setting\n")
	section, _, _ = strings.Cut(section, "\n### ")
	if !found {
		t.Fatal("the section is missing")
	}
	groups := map[string]Decider{"| You |": DeciderOwner, "| Marshal may, you override |": DeciderAutoOwner, "| Nobody |": DeciderFixed}
	documented := map[string]Decider{}
	for line := range strings.Lines(section) {
		for prefix, decider := range groups {
			if !strings.HasPrefix(line, prefix) {
				continue
			}
			for i, part := range strings.Split(line, "`") {
				if i%2 == 1 {
					documented[part] = decider
				}
			}
		}
	}
	want := map[string]Decider{}
	for _, r := range Registry() {
		if r.Place != PlaceStored {
			want[r.Key] = r.Policy.Decider
		}
	}
	for key, decider := range want {
		if documented[key] != decider {
			t.Errorf("%s: documented %q, registered %q", key, documented[key], decider)
		}
	}
	for key := range documented {
		if _, ok := want[key]; !ok {
			t.Errorf("%s is documented but not registered", key)
		}
	}
}

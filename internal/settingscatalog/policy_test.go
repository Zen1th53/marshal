package settingscatalog

import (
	"math"
	"testing"
)

func bound(n int64) *int64 { return &n }

// The policies below state the meaning each setting has today. They are test
// data: no setting is attached to a policy yet.
var (
	workerLimitPolicy   = Policy{Decider: DeciderAutoOwner, Zero: ZeroReset, Weaker: HigherWeaker, Default: NumberValue(4)}
	reworkPolicy        = Policy{Decider: DeciderAutoOwner, Zero: ZeroNone, Weaker: HigherWeaker, Default: NumberValue(2)}
	freshRetryPolicy    = Policy{Decider: DeciderOwner, Zero: ZeroStop, Weaker: HigherWeaker, Default: NumberValue(2)}
	infraRetryPolicy    = Policy{Decider: DeciderOwner, Zero: ZeroUnlimited, Weaker: HigherWeaker, Default: NumberValue(6)}
	verificationPolicy  = Policy{Decider: DeciderOwner, Zero: ZeroDisabled, Weaker: HigherWeaker, Default: NumberValue(1800)}
	cooldownPolicy      = Policy{Decider: DeciderAutoOwner, Zero: ZeroDisabled, Weaker: LowerWeaker, Default: NumberValue(600)}
	failureStreakPolicy = Policy{Decider: DeciderAutoOwner, Zero: ZeroDisabled, Weaker: HigherWeaker, Default: NumberValue(2)}
	manualBuildPolicy   = Policy{Decider: DeciderAutoOwner, Range: Range{Min: bound(1), Max: bound(1440)}, Weaker: HigherWeaker, Default: NumberValue(60)}
	crossReviewPolicy   = Policy{Decider: DeciderOwner, Choices: []string{"required", "off"}, Default: TextValue("required")}
	designReviewPolicy  = Policy{Decider: DeciderOwner, Choices: []string{"required", "on-demand", "off"}, Default: TextValue("on-demand")}
	conformancePolicy   = Policy{Decider: DeciderOwner, Choices: []string{"enforce", "warn", "off"}, Default: TextValue("enforce")}
	modelPolicy         = Policy{Decider: DeciderAutoOwner, Default: TextValue("model-a")}
)

var opposite = map[Effect]Effect{
	EffectStronger: EffectWeaker, EffectWeaker: EffectStronger,
	EffectSame: EffectSame, EffectUnknown: EffectUnknown, EffectIncomparable: EffectIncomparable,
}

func TestPolicyCompare(t *testing.T) {
	n, text, unset, unknown := NumberValue, TextValue, UnsetValue(), PolicyValue{}
	with := func(p Policy, edit func(*Policy)) Policy { edit(&p); return p }
	noDefault := func(p *Policy) { p.Default = PolicyValue{} }

	for _, tc := range []struct {
		name     string
		policy   Policy
		from, to PolicyValue
		want     Effect
	}{
		{"reset raises a lowered limit", workerLimitPolicy, n(2), n(0), EffectWeaker},
		{"reset lowers a raised limit", workerLimitPolicy, n(8), n(0), EffectStronger},
		{"reset to the value in use", workerLimitPolicy, n(4), n(0), EffectSame},
		{"reset and unset are alike", workerLimitPolicy, unset, n(0), EffectSame},
		{"reset with an unknown default", with(workerLimitPolicy, noDefault), n(2), n(0), EffectUnknown},
		{"reset with a default of 0", with(workerLimitPolicy, func(p *Policy) { p.Default = n(0) }), n(2), n(0), EffectUnknown},
		{"reset with an unset default", with(workerLimitPolicy, func(p *Policy) { p.Default = unset }), n(2), n(0), EffectUnknown},
		{"unknown default is not needed for explicit numbers", with(workerLimitPolicy, noDefault), n(2), n(3), EffectWeaker},

		{"none", reworkPolicy, n(2), n(0), EffectStronger},
		{"none from unset", reworkPolicy, unset, n(0), EffectStronger},
		{"none twice", reworkPolicy, n(0), n(0), EffectSame},
		{"stop", freshRetryPolicy, unset, n(0), EffectStronger},
		{"more retries", freshRetryPolicy, n(2), n(3), EffectWeaker},

		{"unlimited", infraRetryPolicy, n(6), n(0), EffectWeaker},
		{"unlimited from unset", infraRetryPolicy, unset, n(0), EffectWeaker},
		{"unlimited is above the largest number", infraRetryPolicy, n(math.MaxInt64), n(0), EffectWeaker},
		{"unlimited twice", infraRetryPolicy, n(0), n(0), EffectSame},
		{"unlimited by default", with(infraRetryPolicy, func(p *Policy) { p.Default = n(0) }), unset, n(6), EffectStronger},

		{"timeout disabled", verificationPolicy, n(1800), n(0), EffectWeaker},
		{"longer timeout", verificationPolicy, n(1800), n(3600), EffectWeaker},
		{"shorter timeout", verificationPolicy, unset, n(900), EffectStronger},
		{"timeout set to its default", verificationPolicy, unset, n(1800), EffectSame},

		{"shorter wait", cooldownPolicy, n(600), n(60), EffectWeaker},
		{"no wait", cooldownPolicy, n(600), n(0), EffectWeaker},
		{"shortest wait to no wait", cooldownPolicy, n(1), n(0), EffectWeaker},
		{"longer wait", cooldownPolicy, unset, n(1200), EffectStronger},
		{"failure streak disabled", failureStreakPolicy, n(2), n(0), EffectWeaker},

		{"0 without a meaning", manualBuildPolicy, n(60), n(0), EffectUnknown},
		{"at the upper bound", manualBuildPolicy, n(60), n(1440), EffectWeaker},
		{"at the lower bound", manualBuildPolicy, n(60), n(1), EffectStronger},
		{"above the range", manualBuildPolicy, n(60), n(1441), EffectUnknown},
		{"default outside the range", with(manualBuildPolicy, func(p *Policy) { p.Default = n(5000) }), n(60), unset, EffectUnknown},
		{"0 with a meaning is outside the range", with(manualBuildPolicy, func(p *Policy) { p.Zero = ZeroReset }), n(30), n(0), EffectWeaker},
		{"empty range", with(manualBuildPolicy, func(p *Policy) { p.Range = Range{Min: bound(5), Max: bound(1)} }), n(3), n(3), EffectUnknown},
		{"negative number", reworkPolicy, n(2), n(-1), EffectUnknown},
		{"smallest number", cooldownPolicy, n(math.MaxInt64), n(math.MinInt64), EffectUnknown},

		{"choice made weaker", crossReviewPolicy, text("required"), text("off"), EffectWeaker},
		{"middle choice to the weakest", conformancePolicy, text("warn"), text("off"), EffectWeaker},
		{"choice from unset", designReviewPolicy, unset, text("required"), EffectStronger},
		{"same choice", conformancePolicy, unset, text("enforce"), EffectSame},
		{"choice not listed", conformancePolicy, text("enforce"), text("strict"), EffectUnknown},
		{"number for a choice", conformancePolicy, text("enforce"), n(1), EffectUnknown},
		{"text for a number", reworkPolicy, n(2), text("2"), EffectUnknown},

		{"another model", modelPolicy, text("model-a"), text("model-b"), EffectIncomparable},
		{"another model from unset", modelPolicy, unset, text("model-b"), EffectIncomparable},
		{"same model", modelPolicy, unset, text("model-a"), EffectSame},
		{"blank model", modelPolicy, text("model-a"), text(""), EffectUnknown},
		{"numbers without a direction", Policy{}, n(1), n(2), EffectIncomparable},
		{"number and name", Policy{}, n(1), text("1"), EffectIncomparable},
		{"unusable direction", Policy{Weaker: "sideways"}, n(1), n(2), EffectIncomparable},

		{"missing value", reworkPolicy, n(2), unknown, EffectUnknown},
		{"both missing", reworkPolicy, unknown, unknown, EffectUnknown},
		{"missing is not 0", reworkPolicy, n(0), unknown, EffectUnknown},
		{"missing is not unset", reworkPolicy, unset, unknown, EffectUnknown},
		{"unset without a policy", Policy{}, unset, unset, EffectUnknown},
		{"0 without a policy", Policy{}, n(0), n(0), EffectUnknown},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := tc.policy.Compare(tc.from, tc.to); got != tc.want {
				t.Errorf("Compare = %q, want %q", got, tc.want)
			}
			if got := tc.policy.Compare(tc.to, tc.from); got != opposite[tc.want] {
				t.Errorf("reverse Compare = %q, want %q", got, opposite[tc.want])
			}
		})
	}
}

func TestCombineEffects(t *testing.T) {
	const (
		same, up, down = EffectSame, EffectStronger, EffectWeaker
		mixed, inc, un = EffectMixed, EffectIncomparable, EffectUnknown
	)
	for _, tc := range []struct {
		effects []Effect
		want    Effect
	}{
		{nil, un},
		{[]Effect{same}, same}, {[]Effect{up}, up}, {[]Effect{down}, down},
		{[]Effect{mixed}, mixed}, {[]Effect{inc}, inc}, {[]Effect{un}, un},
		{[]Effect{"other"}, un},
		{[]Effect{same, same, same}, same},
		{[]Effect{same, up, up}, up},
		{[]Effect{same, down, down}, down},
		{[]Effect{same, up, down}, mixed},
		{[]Effect{mixed, up, same}, mixed},
		{[]Effect{mixed, down, same}, mixed},
		{[]Effect{inc, up, down}, inc},
		{[]Effect{inc, mixed, same}, inc},
		{[]Effect{un, inc, down}, un},
		{[]Effect{un, up, same}, un},
	} {
		orders := [][]Effect{tc.effects}
		if len(tc.effects) == 3 {
			a, b, c := tc.effects[0], tc.effects[1], tc.effects[2]
			orders = [][]Effect{{a, b, c}, {a, c, b}, {b, a, c}, {b, c, a}, {c, a, b}, {c, b, a}}
		}
		for _, effects := range orders {
			if got := CombineEffects(effects...); got != tc.want {
				t.Errorf("CombineEffects(%q) = %q, want %q", effects, got, tc.want)
			}
		}
	}
}

// A preset is judged as one change, with the values the presets really hold.
func TestPresetEffects(t *testing.T) {
	policies := map[string]Policy{
		"control":                  {Choices: []string{"strict", "free"}},
		"cross-review":             crossReviewPolicy,
		"design-review":            designReviewPolicy,
		"architecture-conformance": conformancePolicy,
	}
	values := func(preset string) map[string]string {
		out := map[string]string{}
		for _, entry := range presetEntries(preset) {
			out[entry.key] = entry.value
		}
		if len(out) != len(policies) {
			t.Fatalf("preset %s has %d settings, want %d", preset, len(out), len(policies))
		}
		return out
	}
	change := func(from, to map[string]string) Effect {
		var effects []Effect
		for key, policy := range policies {
			effects = append(effects, policy.Compare(TextValue(from[key]), TextValue(to[key])))
		}
		return CombineEffects(effects...)
	}
	edited := values("balanced")
	edited["cross-review"], edited["design-review"] = "off", "required"

	for _, tc := range []struct {
		name     string
		from, to map[string]string
		want     Effect
	}{
		{"balanced to strict", values("balanced"), values("strict"), EffectStronger},
		{"strict to fast", values("strict"), values("fast"), EffectWeaker},
		{"balanced to balanced", values("balanced"), values("balanced"), EffectSame},
		{"cross-review off, design review required", values("balanced"), edited, EffectMixed},
	} {
		if got := change(tc.from, tc.to); got != tc.want {
			t.Errorf("%s = %q, want %q", tc.name, got, tc.want)
		}
	}
}

func TestOnlyKnownEffectsKeepProtection(t *testing.T) {
	for effect, want := range map[Effect]bool{
		EffectSame: true, EffectStronger: true,
		EffectWeaker: false, EffectMixed: false, EffectIncomparable: false, EffectUnknown: false, "other": false,
	} {
		if got := effect.KeepsProtection(); got != want {
			t.Errorf("%q keeps protection = %v, want %v", effect, got, want)
		}
	}
}

func TestDeciderRights(t *testing.T) {
	for _, tc := range []struct {
		decider          Decider
		automatic, owner bool
	}{
		{DeciderAuto, true, false},
		{DeciderAutoOwner, true, true},
		{DeciderOwner, false, true},
		{DeciderFixed, false, false},
		{DeciderInternal, false, false},
		{"", false, false},
		{"other", false, false},
	} {
		if tc.decider.Automatic() != tc.automatic || tc.decider.OwnerChooses() != tc.owner {
			t.Errorf("%q: automatic %v, owner %v; want %v, %v", tc.decider, tc.decider.Automatic(), tc.decider.OwnerChooses(), tc.automatic, tc.owner)
		}
	}
}

package settingscatalog

import (
	"strconv"
	"strings"

	providerspec "github.com/Zen1th53/marshal/internal/adapter/provider"
	"github.com/Zen1th53/marshal/internal/marshal"
)

// Place says where the value of a registered setting lives.
type Place string

const (
	// PlaceProject is a row of Catalogue, stored with the project's settings.
	PlaceProject Place = "project"
	// PlaceUser is a preference in the user's preferences file.
	PlaceUser Place = "user"
	// PlaceConsole is a preference in the user's preferences file that the
	// Console edits in its own editors. It is not a row of Settings.
	PlaceConsole Place = "console"
	// PlaceProjectFile is a preference in a file of its own in the project.
	PlaceProjectFile Place = "project file"
	// PlaceShown is a value that Settings shows but cannot change there.
	PlaceShown Place = "shown"
	// PlaceStored is part of the stored project settings and is not shown.
	PlaceStored Place = "stored"
)

// Registration records who decides one setting and how its values compare.
type Registration struct {
	Key    string
	Place  Place
	Policy Policy
}

// Registry returns one registration for every setting of this edition. It
// describes the settings and changes none of them. Each call returns a new copy.
func Registry() []Registration {
	rows := registrations()
	policies := map[string]Policy{}
	for _, d := range Catalogue() {
		policies[d.Key] = d.Policy
	}
	for i, r := range rows {
		switch r.Place {
		case PlaceProject:
			rows[i].Policy = policies[r.Key]
		case PlaceUser, PlaceConsole, PlaceProjectFile:
			if r.Key == CodexHomeKey {
				rows[i].Policy.Default = r.Policy.explicit(CodexHomeStart)
				continue
			}
			value, _ := preferenceDefault(r.Key)
			rows[i].Policy.Default = r.Policy.explicit(value)
		}
	}
	return rows
}

// Registered returns the registration of a key or of one of its aliases. It
// reports false for a key this edition does not have: nobody decides it.
func Registered(key string) (Registration, bool) {
	key = Canonical(key)
	if strings.HasPrefix(key, codexHomeChoicePrefix) {
		key = CodexHomeKey // the saved record of one home
	}
	for _, r := range Registry() {
		if r.Key == key {
			return r, true
		}
	}
	return Registration{}, false
}

// Stored reads one side of a change as Get and Preference return it. A blank
// means that the default applies. The result is unknown when a number is expected
// and raw is not one.
func (p Policy) Stored(raw string) PolicyValue {
	if raw == "" {
		return UnsetValue()
	}
	return p.explicit(raw)
}

// explicit reads a value that stands for itself. A blank is unknown.
func (p Policy) explicit(raw string) PolicyValue {
	if raw == "" {
		return PolicyValue{}
	}
	if !p.numeric() {
		return TextValue(raw)
	}
	n, err := strconv.ParseInt(raw, 10, 64)
	if err != nil {
		return PolicyValue{}
	}
	return NumberValue(n)
}

func (p Policy) numeric() bool { return p.Weaker != "" || p.Range.Min != nil }

// attachPolicies gives every catalogue row its registered policy. The default is
// the value a new project uses, so it is written down only once.
func attachPolicies(rows []Descriptor) {
	policies := map[string]Policy{}
	for _, r := range registrations() {
		if r.Place == PlaceProject {
			policies[r.Key] = r.Policy
		}
	}
	defaults := marshal.DefaultSettings()
	for i := range rows {
		p := policies[rows[i].Key]
		raw := rows[i].get(defaults)
		p.Default = p.explicit(effective(defaults, rows[i].Key, &raw))
		rows[i].Policy = p
	}
}

// registrations is the record itself, without the defaults. A new setting needs
// one row here.
func registrations() []Registration {
	by := func(d Decider) Policy { return Policy{Decider: d} }
	choice := func(d Decider, strictestFirst ...string) Policy {
		return Policy{Decider: d, Choices: strictestFirst}
	}
	number := func(d Decider, zero ZeroMeaning, weaker Direction, min, max int64) Policy {
		p := Policy{Decider: d, Zero: zero, Weaker: weaker, Range: Range{Min: &min}}
		if max > 0 {
			p.Range.Max = &max
		}
		return p
	}

	var rows []Registration
	add := func(place Place, key string, p Policy) {
		rows = append(rows, Registration{Key: key, Place: place, Policy: p})
	}
	// The governed edition fixes some project settings and lacks others.
	fixedWhenGoverned := func(key string, p Policy) {
		if EditionLabel == "governed" {
			// The value cannot change, so there is nothing to compare.
			p = by(DeciderFixed)
		}
		add(PlaceProject, key, p)
	}
	absentWhenGoverned := func(key string, p Policy) {
		if EditionLabel != "governed" {
			add(PlaceProject, key, p)
		}
	}

	add(PlaceProject, "work-mode", by(DeciderOwner))
	add(PlaceProject, "review-provider", by(DeciderAutoOwner))
	add(PlaceProject, "final-provider", by(DeciderAutoOwner))
	add(PlaceProject, "acceptance-mode", choice(DeciderOwner, string(marshal.AcceptUser), string(marshal.AcceptMarshalThenUser), string(marshal.AcceptMarshal)))
	add(PlaceProject, "control", choice(DeciderOwner, string(marshal.ControlStrict), string(marshal.ControlFree)))
	fixedWhenGoverned("cross-review", choice(DeciderOwner, string(marshal.CrossReviewRequired), string(marshal.CrossReviewOff)))
	add(PlaceProject, "design-review", choice(DeciderOwner, string(marshal.DesignReviewRequired), string(marshal.DesignReviewOnDemand), string(marshal.DesignReviewOff)))
	fixedWhenGoverned("architecture-conformance", choice(DeciderOwner, string(marshal.ConformanceEnforce), string(marshal.ConformanceWarn), string(marshal.ConformanceOff)))
	add(PlaceProject, "rework-limit", number(DeciderAutoOwner, ZeroNone, HigherWeaker, 1, 0))
	fixedWhenGoverned("worker-stall-minutes", number(DeciderAutoOwner, ZeroDisabled, HigherWeaker, 1, 0))
	// A typed 0 is refused here, so its meaning stays unstated.
	add(PlaceProject, "manual-build-minutes", number(DeciderAutoOwner, "", HigherWeaker, 1, marshal.MaxManualBuildMinutes))
	add(PlaceProject, MarshalModelKey, by(DeciderAutoOwner))
	add(PlaceProject, MarshalEffortKey, by(DeciderAutoOwner))
	for _, provider := range providerspec.WorkerIDs() {
		add(PlaceProject, provider+"-enabled", by(DeciderOwner))
		add(PlaceProject, provider+"-worker-model", by(DeciderAutoOwner))
		add(PlaceProject, provider+"-worker-effort", by(DeciderAutoOwner))
		fixedWhenGoverned(provider+"-limit", number(DeciderAutoOwner, ZeroReset, HigherWeaker, 1, 0))
	}
	fixedWhenGoverned("global-cap", number(DeciderAutoOwner, ZeroReset, HigherWeaker, 1, 0))
	fixedWhenGoverned("failover-order", by(DeciderAutoOwner))
	fixedWhenGoverned("infra-retry-limit", number(DeciderOwner, ZeroUnlimited, HigherWeaker, 1, 0))
	fixedWhenGoverned("infra-failover-streak", number(DeciderAutoOwner, ZeroDisabled, HigherWeaker, 1, 0))
	fixedWhenGoverned("infra-cooldown-seconds", number(DeciderAutoOwner, ZeroDisabled, LowerWeaker, 1, 0))
	fixedWhenGoverned("verification-timeout-seconds", number(DeciderOwner, ZeroDisabled, HigherWeaker, 1, maxTimeoutSeconds))
	absentWhenGoverned("fresh-session-retry-limit", number(DeciderOwner, ZeroStop, HigherWeaker, 1, 0))
	// For these three a blank means cleared, and lists have no order. Changes to
	// them therefore never count as keeping the protection.
	absentWhenGoverned(WorkerTestCommandKey, by(DeciderOwner))
	absentWhenGoverned(WorkerCommandsKey, by(DeciderOwner))
	absentWhenGoverned(WorkerDirsKey, by(DeciderOwner))

	add(PlaceUser, "update-check", by(DeciderOwner))
	add(PlaceUser, "web-auto-open", by(DeciderOwner))
	add(PlaceUser, "thermal-enabled", choice(DeciderOwner, "on", "off"))
	add(PlaceUser, "thermal-trigger", number(DeciderAutoOwner, "", HigherWeaker, 1, 3600))
	add(PlaceUser, "thermal-release", number(DeciderAutoOwner, "", HigherWeaker, 1, 3600))
	add(PlaceUser, "thermal-window", number(DeciderAutoOwner, "", "", 1, 60))
	add(PlaceUser, "display-theme", by(DeciderAutoOwner))
	add(PlaceUser, "display-animation", by(DeciderAutoOwner))
	add(PlaceUser, CrashReportsKey, by(DeciderOwner))
	add(PlaceUser, ReadClaudeLimitsKey, by(DeciderOwner))
	add(PlaceUser, ClaudeChatServicesKey, by(DeciderOwner))
	add(PlaceUser, CodexHomeKey, by(DeciderOwner))
	for _, key := range AdapterKeys() {
		add(PlaceUser, key, by(DeciderOwner))
	}
	if AdapterRequired {
		// Earlier versions stored them. They are ignored.
		add(PlaceStored, ClaudeAdapterKey, by(DeciderInternal))
		add(PlaceStored, CodexAdapterKey, by(DeciderInternal))
	}
	add(PlaceConsole, ConsolePreferenceKey, by(DeciderOwner))

	add(PlaceProjectFile, "notifications", by(DeciderOwner))
	add(PlaceProjectFile, "memory-channel", by(DeciderAutoOwner))
	add(PlaceProjectFile, "session-import", by(DeciderOwner))

	add(PlaceShown, "telemetry", by(DeciderOwner))
	add(PlaceShown, "role-turn-timeout", by(DeciderAutoOwner))
	for _, key := range []string{"independent-verifier", "design-conformance", "scheduler", "preset", "worker-memory-writes"} {
		add(PlaceShown, key, by(DeciderFixed))
	}

	// Old projects may still store the first two. They are ignored.
	add(PlaceStored, "budget", by(DeciderInternal))
	add(PlaceStored, "final-model", by(DeciderInternal))
	add(PlaceStored, "marshal-model-provider", by(DeciderInternal))
	return rows
}

// maxTimeoutSeconds is the longest timeout a duration can hold.
const maxTimeoutSeconds = int64(1<<63-1) / 1_000_000_000

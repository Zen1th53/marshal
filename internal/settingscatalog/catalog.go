// Package settingscatalog describes project settings and their application boundaries.
package settingscatalog

import (
	"errors"
	"fmt"
	"github.com/Zen1th53/marshal/internal/marshal"
	"reflect"
	"strconv"
	"strings"
)

type Descriptor struct {
	Key          string            `json:"key"`
	Label        string            `json:"label"`
	Kind         string            `json:"kind"`
	Units        string            `json:"units"`
	Values       []string          `json:"values"`
	Default      string            `json:"default"`
	Editions     []string          `json:"editions"`
	Scope        string            `json:"scope"`
	Applies      string            `json:"applies"`
	LockReason   string            `json:"lockReason"`
	LockedValues map[string]string `json:"lockedValues,omitempty"`
	Confirm      bool              `json:"confirm"`
	// Advanced rows are quiet: the defaults suit most projects, so they are
	// listed apart from the everyday choices.
	Advanced bool `json:"advanced,omitempty"`
	// OwnerOnly rows weaken a check when changed; only the owner may change
	// them, never the Marshal or a worker.
	OwnerOnly bool   `json:"ownerOnly,omitempty"`
	Help      string `json:"help"`
	// Policy says who decides the setting and how its values compare. It comes
	// from the registry and is not part of the JSON.
	Policy Policy `json:"-"`
	get    func(marshal.Settings) string
	set    func(*marshal.Settings, string) error
}

func field[T ~string | ~int | ~int64](key, kind, units string, values []string, ptr func(*marshal.Settings) *T) Descriptor {
	d := Descriptor{Key: key, Label: key, Kind: kind, Units: units, Values: values, Editions: []string{"default", "governed"}, Scope: "project", Applies: "next run", Help: "Approved and running settings keep their snapshot."}
	d.get = func(s marshal.Settings) string { return fmt.Sprint(*ptr(&s)) }
	d.set = func(s *marshal.Settings, raw string) error {
		v := reflect.ValueOf(ptr(s)).Elem()
		if v.Kind() == reflect.String {
			v.SetString(raw)
		} else {
			n, err := strconv.ParseInt(raw, 10, v.Type().Bits())
			if err != nil || n < 0 {
				return fmt.Errorf("%s needs a non-negative number (%s)", key, units)
			}
			v.SetInt(n)
		}
		return nil
	}
	d.Default = d.get(marshal.DefaultSettings())
	return d
}

func providerEnabledField(provider string) Descriptor {
	key := provider + "-enabled"
	d := Descriptor{
		Key:      key,
		Label:    key,
		Kind:     "enum",
		Values:   []string{"on", "off"},
		Default:  "on",
		Editions: []string{"default", "governed"},
		Scope:    "project",
		Applies:  "next admission",
		Help:     "Controls worker and hand-in review eligibility for this provider. Changes apply when new work starts.",
	}
	d.get = func(s marshal.Settings) string {
		if s.ProviderEnabled(provider) {
			return "on"
		}
		return "off"
	}
	d.set = func(s *marshal.Settings, raw string) error {
		switch strings.ToLower(strings.TrimSpace(raw)) {
		case "on":
			return s.SetProviderEnabled(provider, true)
		case "off":
			return s.SetProviderEnabled(provider, false)
		default:
			return fmt.Errorf("%s needs on|off", key)
		}
	}
	return d
}

func workerStallField() Descriptor {
	d := Descriptor{
		Key:      "worker-stall-minutes",
		Label:    "worker-stall-minutes",
		Kind:     "integer",
		Units:    "minutes",
		Editions: []string{"default", "governed"},
		Scope:    "project",
		Applies:  "next run",
		Help:     "Approved and running settings keep their snapshot.",
	}
	d.get = func(s marshal.Settings) string {
		if s.WorkerStallOff {
			return "0"
		}
		if s.WorkerStallMinutes == 0 {
			return ""
		}
		return strconv.Itoa(s.WorkerStallMinutes)
	}
	d.set = func(s *marshal.Settings, raw string) error {
		trimmed := strings.ToLower(strings.TrimSpace(raw))
		if trimmed == "" || trimmed == "default" {
			s.WorkerStallMinutes = 0
			s.WorkerStallOff = false
			return nil
		}
		if trimmed == "off" {
			s.WorkerStallMinutes = 0
			s.WorkerStallOff = true
			return nil
		}
		n, err := strconv.Atoi(trimmed)
		if err != nil || n < 0 {
			return fmt.Errorf("worker-stall-minutes needs a non-negative number (minutes) or off")
		}
		s.WorkerStallMinutes = n
		s.WorkerStallOff = n == 0
		return nil
	}
	d.Default = d.get(marshal.DefaultSettings())
	return d
}

// manualBuildField is the time one Manual build attempt may take before
// Marshal stops its worker. The unfinished work stays in the task's worktree
// and the next build of the task continues from it.
func manualBuildField() Descriptor {
	d := Descriptor{
		Key:      "manual-build-minutes",
		Label:    "manual-build-minutes",
		Kind:     "integer",
		Units:    "minutes",
		Editions: []string{"default", "governed"},
		Scope:    "project",
		Applies:  "next build",
		Help:     manualBuildHelp(),
	}
	d.get = func(s marshal.Settings) string {
		if s.ManualBuildMinutes > 0 {
			return strconv.Itoa(s.ManualBuildMinutes)
		}
		return ""
	}
	d.set = func(s *marshal.Settings, raw string) error {
		trimmed := strings.ToLower(strings.TrimSpace(strings.TrimSuffix(strings.TrimSpace(raw), "m")))
		if trimmed == "" || trimmed == "default" {
			s.ManualBuildMinutes = 0
			return nil
		}
		n, err := strconv.Atoi(trimmed)
		if err != nil || n < 1 || n > marshal.MaxManualBuildMinutes {
			return fmt.Errorf("manual-build-minutes needs a number of minutes from 1 to %d (24 hours), or default", marshal.MaxManualBuildMinutes)
		}
		s.ManualBuildMinutes = n
		return nil
	}
	d.Default = strconv.Itoa(marshal.DefaultManualBuildMinutes)
	return d
}

// manualBuildHelp says what happens to a build's work at the limit, as each
// edition really does it.
func manualBuildHelp() string {
	help := fmt.Sprintf("Time one Manual build may take before its worker is stopped (1 to %d minutes). ", marshal.MaxManualBuildMinutes)
	if marshal.ManualSafeguardsOptional {
		help += "The unfinished work stays in the task's worktree and the next build continues from it."
	} else {
		help += "The unfinished work stays in the task's worktree for you to look at; the next build starts afresh in a new worktree."
	}
	return help + " Reviews, merges and checks keep their own limit (MARSHAL_ROLE_TURN_TIMEOUT)."
}

func Catalogue() []Descriptor {
	workMode := field("work-mode", "enum", "", []string{string(marshal.WorkModeAuto), string(marshal.WorkModeManual)}, func(s *marshal.Settings) *marshal.WorkMode { return &s.WorkMode })
	workMode.Default = string(marshal.WorkModeAuto)
	workMode.Applies = "between goals"
	workMode.Help = "Auto follows the pipeline. Manual waits for an owner command at each stage."
	if marshal.AutoLocked() {
		workMode.Values = []string{string(marshal.WorkModeManual)}
		workMode.Default = string(marshal.WorkModeManual)
		workMode.LockedValues = map[string]string{string(marshal.WorkModeAuto): strings.TrimSuffix(marshal.AutoLockedText, ".")}
	}
	rows := []Descriptor{
		workMode,
		field("review-provider", "enum", "", []string{"any", "codex", "claude", "opencode", "agy"}, func(s *marshal.Settings) *string { return &s.ReviewProvider }),
		field("final-provider", "enum", "", []string{"any", "codex", "claude", "opencode", "agy"}, func(s *marshal.Settings) *string { return &s.ReviewPolicy.FinalProvider }),
		field("acceptance-mode", "enum", "", []string{"marshal", "marshal-then-user", "user"}, func(s *marshal.Settings) *marshal.AcceptanceMode { return &s.AcceptanceMode }),
		field("control", "enum", "", []string{"free", "strict"}, func(s *marshal.Settings) *marshal.Control { return &s.Control }),
		field("cross-review", "enum", "", []string{"required", "off"}, func(s *marshal.Settings) *marshal.CrossReviewPolicy { return &s.ReviewPolicy.CrossReview }),
		field("design-review", "enum", "", []string{"on-demand", "required", "off"}, func(s *marshal.Settings) *marshal.DesignReviewPolicy { return &s.ReviewPolicy.Design }),
		field("architecture-conformance", "enum", "", []string{"enforce", "warn", "off"}, func(s *marshal.Settings) *marshal.ConformancePolicy { return &s.ReviewPolicy.Conformance }),
		field("rework-limit", "integer", "attempts", nil, func(s *marshal.Settings) *int { return &s.ReworkLimit }),
		workerStallField(),
		manualBuildField(),
		providerEnabledField("codex"),
		providerEnabledField("claude"),
		providerEnabledField("agy"),
		providerEnabledField("opencode"),
	}
	rows = append(rows, marshalChatFields()...)
	rows = append(rows, editionRows()...)
	rows = append(rows, workerDefaultRows()...)
	for i := range rows {
		if rows[i].Key == "review-provider" {
			rows[i].Applies = "next hand-in review"
			rows[i].Help = "Provider for hand-in reviews. Any picks a strong model on an enabled, signed-in provider with room."
		}
		if rows[i].Key == "final-provider" {
			rows[i].Applies = "to the next final check, including a retry in this run"
			rows[i].Default = "any"
			rows[i].Help = "Final verifier family: any prefers a different implementing family; a pin still requires native identity, a fresh session and exact commit binding."
		}
		if rows[i].Key == "control" {
			rows[i].Default = string(marshal.DefaultSettings().EffectiveControl())
		}
		if rows[i].Key == "rework-limit" {
			rows[i].Help += " Zero allows no rework attempts."
		}
		configureEditionDescriptor(&rows[i])
		rows[i].OwnerOnly = OwnerOnlyKey(rows[i].Key)
		rows[i].Advanced = AdvancedKey(rows[i].Key)
	}
	attachPolicies(rows)
	return rows
}

// ErrOwnerOnly is returned when anything but the owner changes a setting that
// weakens a check.
var ErrOwnerOnly = errors.New("only the owner can change a setting that weakens a check")

const (
	WorkerCommandsKey = "worker-allow-commands"
	WorkerDirsKey     = "worker-read-dirs"
)

func WorkerGrantKey(key string) bool {
	key = Canonical(key)
	return EditionLabel == "default" && (key == WorkerCommandsKey || key == WorkerDirsKey)
}

func WorkerGrantReply(s marshal.Settings, key string) string {
	if key == WorkerDirsKey && s.WorkerReadDirs == "" || key == WorkerCommandsKey && s.WorkerAllowCommands == "" {
		return key + " cleared. This applies to the next build."
	}
	if key == WorkerDirsKey {
		return fmt.Sprintf("%s set to: %s. Claude and agy workers may read these folders from the next build (read only); Codex workers already could.", key, s.WorkerReadDirs)
	}
	return fmt.Sprintf("%s set to: %s. Claude and agy workers may run these from the next build; Codex workers already could.", key, s.WorkerAllowCommands)
}

// OwnerOnlyKey reports whether key is a switch that weakens a check
// (design-review, architecture-conformance, cross-review). The defaults stay
// on, enforce and required.
func OwnerOnlyKey(key string) bool {
	if WorkerGrantKey(key) {
		return true
	}
	switch Canonical(key) {
	case "design-review", "architecture-conformance", "cross-review":
		return true
	}
	return false
}

// AdvancedKey reports whether key is an Advanced row: the stall window, the
// provider limits, the global cap, the failover order and provider enablement
// (default on), with the timing and recovery rows the Web Board already kept
// under Advanced. The providers are named: a suffix match would sweep in
// rework-limit and the retry limits.
func AdvancedKey(key string) bool {
	switch Canonical(key) {
	case "worker-stall-minutes", "global-cap", "failover-order":
		return true
	case "manual-build-minutes", WorkerTestCommandKey, WorkerCommandsKey, WorkerDirsKey, "infra-retry-limit", "infra-failover-streak",
		"infra-cooldown-seconds", "verification-timeout-seconds", "fresh-session-retry-limit":
		return true
	case "codex-limit", "claude-limit", "agy-limit", "opencode-limit",
		"codex-enabled", "claude-enabled", "agy-enabled", "opencode-enabled":
		return true
	}
	return false
}

func Canonical(key string) string {
	key = strings.ToLower(key)
	for _, p := range []string{"codex", "claude", "agy", "opencode", "antigravity"} {
		if key == p || key == p+"-concurrency" || key == p+"-limit" {
			if p == "antigravity" {
				p = "agy"
			}
			return p + "-limit"
		}
		if key == p+"-enabled" {
			if p == "antigravity" {
				p = "agy"
			}
			return p + "-enabled"
		}
		if what, ok := strings.CutPrefix(key, p+"-worker-"); ok && p == "antigravity" {
			return "agy-worker-" + what
		}
	}
	if key == "global-limit" || key == "global-concurrency" {
		return "global-cap"
	}
	if key == "work_mode" {
		return "work-mode"
	}
	if key == "manual-build" || key == "build-minutes" || key == "manual-build-timeout" {
		return "manual-build-minutes"
	}
	if key == "worker-stall" {
		return "worker-stall-minutes"
	}
	if key == "verification-timeout" {
		return "verification-timeout-seconds"
	}
	if key == "infra-cooldown" {
		return "infra-cooldown-seconds"
	}
	return key
}

func Find(key string) (Descriptor, error) {
	key = Canonical(key)
	for _, d := range Catalogue() {
		if d.Key == key {
			return d, nil
		}
	}
	return Descriptor{}, fmt.Errorf("unknown setting %q", key)
}

func Get(s marshal.Settings, key string) (string, error) {
	d, err := Find(key)
	if err != nil {
		return "", err
	}
	return d.get(s), nil
}

// Apply returns a validated copy. Failure never changes the caller's value.
func Apply(s marshal.Settings, key, value string) (marshal.Settings, error) {
	key = Canonical(key)
	d, err := Find(key)
	if err != nil {
		return s, err
	}
	if d.LockReason != "" {
		if isReviewPolicyKey(key) {
			return s, fmt.Errorf("%s: %s: %w", key, d.LockReason, marshal.ErrReviewPolicyLocked)
		}
		return s, fmt.Errorf("%s: %s", key, d.LockReason)
	}
	if key == "work-mode" && value == string(marshal.WorkModeAuto) && marshal.AutoLocked() {
		return s, marshal.ErrAutoLocked
	}
	if reason, locked := d.LockedValues[value]; locked {
		if isReviewPolicyKey(key) {
			return s, fmt.Errorf("%s=%s: %s: %w", key, value, reason, marshal.ErrReviewPolicyLocked)
		}
		return s, fmt.Errorf("%s=%s: %s", key, value, reason)
	}
	if value == "" && (key == "work-mode" || key == "review-provider") {
		return s, fmt.Errorf("%s needs %s", key, strings.Join(d.Values, " or "))
	}
	next := s
	if err = d.set(&next, value); err != nil {
		return s, err
	}
	if err = next.Validate(); err != nil {
		return s, err
	}
	return next, nil
}

func Validate(s marshal.Settings, key, value string) error {
	_, err := Apply(s, key, value)
	return err
}

// Effective separates legacy/unconfigured values from the values used by a new run.
func Effective(s marshal.Settings, key string) string {
	return effective(s, Canonical(key), nil)
}

// Rows already has the raw value. Avoid rebuilding the catalogue via Get
// for every row that has no special runtime default.
func effective(s marshal.Settings, key string, raw *string) string {
	if key == "control" {
		return string(s.EffectiveControl())
	}
	switch key {
	case "work-mode":
		return string(marshal.ProjectWorkMode(s.EffectiveWorkMode()))
	case "cross-review":
		return string(s.ReviewPolicy.Effective().CrossReview)
	case "design-review":
		return string(s.ReviewPolicy.Effective().Design)
	case "architecture-conformance":
		return string(s.ReviewPolicy.Effective().Conformance)
	case "review-provider":
		return s.EffectiveReviewProvider()
	case "final-provider":
		return s.ReviewPolicy.Effective().FinalProvider
	case "manual-build-minutes":
		if s.ManualBuildMinutes > 0 {
			return strconv.Itoa(s.ManualBuildMinutes)
		}
		return strconv.Itoa(marshal.DefaultManualBuildMinutes)
	}
	if v, ok := editionEffective(s, key); ok {
		return v
	}
	if v, ok := marshalChatEffective(s, key); ok {
		return v
	}
	if raw != nil {
		return *raw
	}
	v, _ := Get(s, key)
	return v
}

type Row struct {
	NotDelivered string `json:"notDelivered,omitempty"`
	Key          string `json:"key"`
	Value        string `json:"value"`
	Effective    string `json:"effective"`
	Next         string `json:"next"`
	Applies      string `json:"applies"`
	LockedReason string `json:"lockedReason"`
	Source       string `json:"source"`
	Help         string `json:"help"`
	Units        string `json:"units"`
	Scope        string `json:"scope"`
	Advanced     bool   `json:"advanced,omitempty"`
	OwnerOnly    bool   `json:"ownerOnly,omitempty"`
	// Pick is the value Marshal would choose and PickReason why. An empty Pick
	// means that Marshal names no value; Source then says what is known.
	Pick string `json:"pick,omitempty"`
	// Empty says that the setting was read and nothing is entered. An empty
	// Value without it was not reported.
	Empty      bool   `json:"empty,omitempty"`
	PickReason string `json:"pickReason,omitempty"`
}

func isReviewPolicyKey(key string) bool {
	switch key {
	case "cross-review", "design-review", "architecture-conformance", "final-provider":
		return true
	}
	return false
}

// Rows returns the project setting rows for display.
func Rows(s marshal.Settings, revision int64) []Row {
	out := []Row{}
	for _, d := range Catalogue() {
		source := "project"
		if revision == 0 {
			source = "catalogue default"
		}
		raw := d.get(s)
		effective := effective(s, d.Key, &raw)
		if raw != effective {
			source = "runtime default"
			if d.Key == "work-mode" || d.Key == "review-provider" {
				raw = effective
			}
		}
		if d.LockReason != "" {
			source = "edition policy"
		}
		if d.Key == WorkerTestCommandKey {
			raw = marshal.DisplayWorkerTestCommand(raw)
			effective = marshal.DisplayWorkerTestCommand(effective)
		}
		out = append(out, Row{Key: d.Key, Value: raw, Effective: effective, Next: effective, Applies: d.Applies, LockedReason: d.LockReason, Source: source, Help: d.Help, Units: d.Units, Scope: d.Scope, Advanced: d.Advanced, OwnerOnly: d.OwnerOnly})
	}
	return out
}

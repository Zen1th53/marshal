package settingscatalog

import (
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/Zen1th53/marshal/internal/marshal"
)

func TestEditionDefaultsAndApplyBoundaries(t *testing.T) {
	s := marshal.DefaultSettings()
	for _, d := range Catalogue() {
		raw, err := Get(s, d.Key)
		if err != nil {
			t.Fatal(err)
		}
		if d.Key == "work-mode" {
			continue // The unset storage value is not an operator choice.
		}
		if d.LockReason != "" {
			if _, err = Apply(s, d.Key, raw); err == nil {
				t.Fatalf("unlocked %s", d.Key)
			}
			continue
		}
		next, err := Apply(s, d.Key, raw)
		if err != nil || !reflect.DeepEqual(next, s) {
			t.Fatalf("round trip %s: %+v %v", d.Key, next, err)
		}
	}
	if next, err := Apply(s, "rework-limit", "-1"); err == nil || !reflect.DeepEqual(next, s) {
		t.Fatal("invalid edit changed settings")
	}
	for _, key := range []string{"ultra-concurrency", "execution-rights", "final-model"} {
		if _, err := Apply(s, key, "0"); err == nil {
			t.Fatalf("%s is not a setting any more", key)
		}
	}
}

func TestPreferenceAtomicRecordAndOptOuts(t *testing.T) {
	path := filepath.Join(t.TempDir(), "preferences.json")
	p, err := ApplyPreference(path, "web-auto-open", "off", "owner", 0)
	if err != nil {
		t.Fatal(err)
	}
	if p.Revision != 1 || len(p.Changes) != 1 || p.Changes[0].ID == "" {
		t.Fatal(p)
	}
	if _, err = ApplyPreference(path, "thermal-release", "100", "owner", 1); err == nil {
		t.Fatal("invalid hysteresis accepted")
	}
	after, err := ReadPreferences(path)
	if err != nil || !reflect.DeepEqual(p, after) {
		t.Fatal("failed write changed preference", after, err)
	}
	if _, err = ApplyPreference(path, "web-auto-open", "on", "owner", 0); err == nil {
		t.Fatal("stale preference accepted")
	}
	for _, r := range UserRows(p, func(k string) string {
		if k == "MARSHAL_NO_UPDATE_CHECK" {
			return "1"
		}
		if k == "MARSHAL_WEB_OPEN" {
			return "0"
		}
		return ""
	}) {
		if r.Key == "update-check" || r.Key == "web-auto-open" {
			if r.Effective != "off" {
				t.Fatal(r)
			}
		}
	}
}

func TestScopedPreferenceKeepsLegacyValueAndReceiptTogether(t *testing.T) {
	path := filepath.Join(t.TempDir(), "notify")
	if err := os.WriteFile(path, []byte("off\n"), 0600); err != nil {
		t.Fatal(err)
	}
	p, err := ReadScopedPreference(path, "notifications")
	if err != nil || Preference(p, "notifications") != "off" {
		t.Fatal(p, err)
	}
	p, err = WriteScopedPreference(path, "notifications", "on", "owner")
	if err != nil || len(p.Changes) != 1 || p.Changes[0].Old != "off" {
		t.Fatal(p, err)
	}
	saved, err := ReadScopedPreference(path, "notifications")
	if err != nil || !reflect.DeepEqual(p, saved) {
		t.Fatal(saved, err)
	}
	if _, err = WriteScopedPreference(path, "notifications", "invalid", "owner"); err == nil {
		t.Fatal("invalid preference committed")
	}
	saved, err = ReadScopedPreference(path, "notifications")
	if err != nil || !reflect.DeepEqual(p, saved) {
		t.Fatal("failure changed prior value", saved, err)
	}
}

func TestProviderAndRuntimeLimitRowsExposeEffectiveValues(t *testing.T) {
	s := marshal.DefaultSettings()
	next, err := Apply(s, "codex-enabled", "off")
	if err != nil {
		t.Fatal(err)
	}
	if Effective(next, "codex-enabled") != "off" || Effective(next, "claude-enabled") != "on" {
		t.Fatalf("provider effective values wrong: codex=%s claude=%s", Effective(next, "codex-enabled"), Effective(next, "claude-enabled"))
	}
	if _, err := Apply(s, "codex-enabled", "maybe"); err == nil {
		t.Fatal("invalid provider enablement accepted")
	}
	rows := map[string]Row{}
	for _, r := range Rows(next, 1) {
		rows[r.Key] = r
	}
	for _, key := range []string{"codex-enabled", "claude-enabled", "agy-enabled", "opencode-enabled", "worker-stall-minutes", "infra-retry-limit", "verification-timeout-seconds"} {
		if _, ok := rows[key]; !ok {
			t.Fatalf("missing catalogue row %s", key)
		}
	}
	if rows["codex-enabled"].Applies != "next admission" {
		t.Fatalf("codex-enabled applies = %q, want next admission", rows["codex-enabled"].Applies)
	}
}

func TestWorkModeCatalogueOperatorValues(t *testing.T) {
	settings := marshal.DefaultSettings()
	d, err := Find("work_mode")
	if err != nil || d.Key != "work-mode" || !reflect.DeepEqual(d.Values, []string{"auto", "manual"}) || Effective(settings, d.Key) != "auto" {
		t.Fatalf("work-mode catalogue = %+v, %v", d, err)
	}
	for _, row := range Rows(settings, 0) {
		if row.Key == "work-mode" && (row.Value != "auto" || row.Source != "runtime default") {
			t.Fatalf("work-mode row = %+v", row)
		}
	}
	next, err := Apply(settings, "work_mode", "auto")
	if err != nil || next.WorkMode != marshal.WorkModeAuto {
		t.Fatalf("could not configure auto: %+v, %v", next, err)
	}
	if manual, err := Apply(next, d.Key, "manual"); err != nil || manual.WorkMode != marshal.WorkModeManual {
		t.Fatalf("manual setting = %+v, %v", manual, err)
	}
	if _, err := Apply(next, d.Key, ""); err == nil {
		t.Fatal("operator can clear the mode")
	}
}

// Marshal has no budget: the six ceiling keys are not settings any more, and a
// stored value is ignored.
func TestBudgetCeilingsAreNotSettings(t *testing.T) {
	settings := marshal.DefaultSettings()
	for _, key := range []string{"task-tokens", "plan-tokens", "task-money", "plan-money", "task-wall-seconds", "plan-wall-seconds", "goal-wall-time-seconds"} {
		if _, err := Apply(settings, key, "1"); err == nil {
			t.Errorf("%s could still be written", key)
		}
		if _, err := Get(settings, key); err == nil {
			t.Errorf("%s is still a setting", key)
		}
	}
}

func TestPresetLabelRemainsReadOnly(t *testing.T) {
	settings := marshal.DefaultSettings()
	settings.Control = marshal.ControlStrict
	settings.ReviewPolicy.CrossReview = marshal.CrossReviewRequired
	settings.ReviewPolicy.Design = marshal.DesignReviewRequired
	settings.ReviewPolicy.Conformance = marshal.ConformanceEnforce
	if got := PresetFor(settings); got != "strict" {
		t.Fatalf("preset label = %q", got)
	}
	settings.Control = marshal.ControlFree
	if got := PresetFor(settings); got != "custom" {
		t.Fatalf("preset label = %q", got)
	}
}

func TestModelSettingSyntaxRule(t *testing.T) {
	modelKeys := []string{
		MarshalModelKey,
		"claude-worker-model",
		"codex-worker-model",
		"agy-worker-model",
		"opencode-worker-model",
	}
	validValues := []string{
		"invalid",
		"INVALID",
		"a",
		strings.Repeat("a", 80),
		"AZaz09._-/:1",
		"ollama/qwen3:latest",
		"claude-sonnet-4.5",
	}
	invalidValues := []string{
		strings.Repeat("a", 81),
		"bad model",
		"bad!model",
		"opus[1m]",
		"model@1",
		"model;rm",
		"mödél",
		"-m",
		"--dangerously-skip-permissions",
	}

	base := marshal.DefaultSettings()
	for _, key := range modelKeys {
		for _, v := range validValues {
			next, err := Apply(base, key, v)
			if err != nil {
				t.Fatalf("%s rejected valid model %q: %v", key, v, err)
			}
			got, err := Get(next, key)
			if err != nil || got != v {
				t.Fatalf("%s stored %q (err=%v), want %q", key, got, err, v)
			}
		}
		for _, v := range invalidValues {
			next, err := Apply(base, key, v)
			if err == nil {
				t.Fatalf("%s accepted invalid model %q", key, v)
			}
			for _, want := range []string{key, "1 to 80", "letters", "digits"} {
				if !strings.Contains(err.Error(), want) {
					t.Fatalf("%s error for %q missing %q: %v", key, v, want, err)
				}
			}
			if !reflect.DeepEqual(next, base) {
				t.Fatalf("%s failed apply changed settings for %q", key, v)
			}
		}
	}
}

func TestRowsReuseCatalogue(t *testing.T) {
	s := marshal.DefaultSettings()
	single := testing.AllocsPerRun(5, func() { _ = Catalogue() })
	rows := testing.AllocsPerRun(5, func() { _ = Rows(s, 0) })
	if rows > single*5 {
		t.Fatalf("building rows allocated %.0f times vs %.0f for one catalogue", rows, single)
	}
	for _, row := range Rows(s, 0) {
		if row.Key != WorkerTestCommandKey && row.Effective != Effective(s, row.Key) {
			t.Errorf("effective value changed for %s", row.Key)
		}
	}
}

func TestFinalCheckerTiming(t *testing.T) {
	for _, row := range Catalogue() {
		if row.Key == "final-provider" && !strings.Contains(row.Applies, "next final check") {
			t.Fatal(row.Applies)
		}
	}
}

package decide

import (
	"fmt"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/Zen1th53/marshal/internal/marshal"
	"github.com/Zen1th53/marshal/internal/model"
	"github.com/Zen1th53/marshal/internal/settingscatalog"
	"github.com/Zen1th53/marshal/internal/store"
)

func strong(id string, efforts ...string) Model {
	return Model{ID: id, Strength: Strong, Efforts: efforts, Room: read(true)}
}

func with(m Model, change func(*Model)) Model {
	change(&m)
	return m
}

func inUse(m *Model)     { m.InUse = true }
func byDefault(m *Model) { m.Default = true }
func full(m *Model)      { m.Room = read(false) }
func weak(m *Model)      { m.Strength = Weak }
func unrated(m *Model)   { m.Strength = StrengthUnknown }

func offers(models ...Model) Catalog {
	return Catalog{SignedIn: read(true), Models: read(models)}
}

func TestWorkerModel(t *testing.T) {
	signedOut, unsure, unlisted, old := offers(strong("a")), offers(strong("a")), offers(strong("a")), offers(strong("a"))
	signedOut.SignedIn = read(false)
	unsure.SignedIn = Reading[bool]{}
	unlisted.Models = Reading[[]Model]{}
	old.Models = stale([]Model{strong("a")})
	for name, c := range map[string]struct {
		setting   string
		catalog   Catalog
		want, why string
		rejected  string
	}{
		// The setting may use a short name for a model with a full one.
		"in use": {"sonnet-5.5", offers(with(strong("opus"), byDefault), with(strong("claude-sonnet-5-5"), inUse)),
			"sonnet-5.5", "the model in use; it is strong", ""},
		"a name that carries the effort": {"gemini-4-neon", offers(with(strong("gemini-4-neon-high"), inUse)),
			"gemini-4-neon", "the model in use", ""},
		"in use at its limit": {"b", offers(strong("a"), with(with(strong("b"), inUse), full), with(strong("c"), byDefault)),
			"c", "The model in use is at its limit.", "b:no-room"},
		"in use weak": {"b", offers(strong("a"), with(with(strong("b"), inUse), weak)),
			"a", "The model in use is for advice only.", "b:weak-model"},
		"in use not rated": {"b", offers(strong("a"), with(with(strong("b"), inUse), unrated)),
			"a", "could not be confirmed", "b:strength-unknown"},
		"in use not offered":  {"gone", offers(strong("a")), "a", "not one that the provider offers", "gone:not-offered"},
		"provider's choice":   {"none", offers(strong("a"), with(strong("b"), byDefault)), "b", "the provider's default", ""},
		"first strong one":    {"none", offers(with(strong("a"), weak), strong("b"), strong("c")), "b", "", "a:weak-model"},
		"limit not known":     {"b", offers(with(strong("b"), func(m *Model) { inUse(m); m.Room = stale(false) })), "b", "limit is not known", ""},
		"nothing fits":        {"none", offers(with(strong("a"), weak), with(strong("b"), full)), "", "No model", "a:weak-model b:no-room"},
		"no models":           {"none", offers(), "", "lists no models", ""},
		"nameless model":      {"none", offers(strong("")), "", "lists no models", ""},
		"signed out":          {"a", signedOut, "", "not signed in", ""},
		"sign-in not known":   {"a", unsure, "", "could not be confirmed", ""},
		"models not known":    {"a", unlisted, "", "not known", ""},
		"models from earlier": {"a", old, "", "not known", ""},
	} {
		t.Run(name, func(t *testing.T) {
			d := WorkerModel(automatic("codex-worker-model", c.setting), c.catalog)
			check(t, d, c.want, c.why)
			var rejected []string
			for _, r := range d.Rejected {
				rejected = append(rejected, r.Value.Text+":"+r.Reason)
			}
			if got := strings.Join(rejected, " "); got != c.rejected {
				t.Errorf("rejected %q, want %q", got, c.rejected)
			}
			if c.want == c.setting && d.Effect != settingscatalog.EffectSame {
				t.Errorf("same model, but effect %q", d.Effect)
			}
		})
	}
}

func TestWorkerModelOfTheOwnerStays(t *testing.T) {
	s := automatic("codex-worker-model", "small")
	s.Record.Pin = "project-setting"
	d := WorkerModel(s, offers(strong("large"), with(with(strong("small"), inUse), weak)))
	check(t, d, "large", "The model in use is for advice only. The owner's own value stays.")
	if d.Effective != value("small") || d.Pin != "project-setting" {
		t.Errorf("the owner's choice is not in the record: %+v", d)
	}
}

func TestWorkerEffort(t *testing.T) {
	for name, c := range map[string]struct {
		setting   string
		catalog   Catalog
		want, why string
	}{
		"listed": {"medium", offers(strong("a"), with(strong("b", "low", "medium"), inUse)), "medium", "takes the effort in use"},
		"carried by the name": {"high", offers(with(strong("gemini-4-neon-high"), func(m *Model) { inUse(m); m.NameEffort = "high" })),
			"high", "takes the effort in use"},
		"judged on the provider's default": {"high", offers(strong("a"), with(strong("b", "high"), byDefault)), "high", ""},
		"not listed":                       {"max", offers(with(strong("a", "low", "high"), inUse), strong("b", "max")), "none", "the provider chooses"},
		"no efforts at all":                {"high", offers(with(strong("a"), inUse)), "none", "the provider chooses"},
		"none set":                         {"none", offers(strong("a", "high")), "none", "No effort is set"},
		"model not known":                  {"high", offers(strong("a", "high")), "", "not known which model"},
	} {
		t.Run(name, func(t *testing.T) {
			d := WorkerEffort(automatic("codex-worker-effort", c.setting), c.catalog)
			check(t, d, c.want, c.why)
			if wantRejected := c.want == "none" && c.setting != "none"; wantRejected != (len(d.Rejected) == 1) {
				t.Errorf("rejected %+v", d.Rejected)
			}
		})
	}
	s := automatic("codex-worker-effort", "max")
	s.Record.Pin = "project-setting"
	check(t, WorkerEffort(s, offers(with(strong("a", "low"), inUse))), "none", "The owner's own value stays.")
}

func TestWorkerRulesNeedAValueAndARight(t *testing.T) {
	for _, rule := range []func(Setting, Catalog) store.SettingDecision{WorkerModel, WorkerEffort} {
		s := automatic("codex-worker-model", "a")
		s.Record.Effective = store.SettingDecisionValue{}
		check(t, rule(s, offers(strong("a"))), "", "could not be read")
		s = automatic("codex-worker-model", "a")
		s.Policy.Decider = settingscatalog.DeciderOwner
		check(t, rule(s, offers(strong("a"))), "", "not Marshal's to choose")
	}
}

// A provider can list hundreds of models with long names. The record still fits
// in the log, and says how many models it does not name.
func TestLongCatalogInTheLog(t *testing.T) {
	log := openLog(t)
	var models []Model
	for i := range 400 {
		models = append(models, with(strong(fmt.Sprintf("vendor/%0190d", i)), weak))
	}
	models = append(models, strong(strings.Repeat("x", 600)))
	none := WorkerModel(automatic("opencode-worker-model", "none"), offers(models...))
	check(t, none, "", "not named here: 389.")
	recorded(t, log, none, true)

	s := automatic("opencode-worker-model", strings.Repeat("m", maxNameBytes))
	s.Record.Pin = "project-setting"
	last := strings.Repeat("y", maxNameBytes)
	d := WorkerModel(s, offers(append(models, strong(last))...))
	check(t, d, last, "The owner's own value stays.")
	recorded(t, log, d, true)
	recorded(t, log, d, false)
}

// Settings a project already has stay as they are, whatever the rules say.
func TestSavedSettingsStay(t *testing.T) {
	log := openLog(t)
	if err := log.InitProject(t.Context(), model.Project{ID: "p", Repository: "example/repo", DefaultBranch: "main", PackVersion: "v1"}); err != nil {
		t.Fatal(err)
	}
	settings := marshal.DefaultSettings()
	settings.ReworkLimit++
	settings.WorkerModels, settings.WorkerEfforts = "codex=gpt-6-mini,opencode=vendor/small", "claude=high"
	if _, err := log.SetMarshalSettingsAs(t.Context(), "p", settings, 0, "owner"); err != nil {
		t.Fatal(err)
	}
	before, err := log.GetMarshalSettings(t.Context(), "p")
	if err != nil {
		t.Fatal(err)
	}

	decisions := append(capDecisions(t, before.Value), FailoverOrder(registered(t, "failover-order", before.Value), allProviders(50)))
	for _, provider := range marshal.DefaultProviderOrder() {
		catalog := offers(strong("large", "low"), with(with(strong("small"), inUse), weak))
		decisions = append(decisions,
			WorkerModel(registered(t, provider+"-worker-model", before.Value), catalog),
			WorkerEffort(registered(t, provider+"-worker-effort", before.Value), catalog))
	}
	chosen := 0
	for _, d := range decisions {
		recorded(t, log, d, true)
		recorded(t, log, d, false)
		if d.Proposed.State == store.SettingValueSet && d.Proposed != d.Effective {
			chosen++
		}
	}
	if chosen < 4 {
		t.Fatalf("only %d rules would choose another value", chosen)
	}
	after, err := log.GetMarshalSettings(t.Context(), "p")
	if err != nil || !reflect.DeepEqual(after, before) {
		t.Fatalf("settings changed: %+v, %v; want %+v", after, err, before)
	}
}

func TestWorkerRulesLeaveTheCatalogAlone(t *testing.T) {
	models := []Model{strong("a"), strong(""), with(strong("b", "high"), byDefault), with(strong("c"), inUse)}
	given := slices.Clone(models)
	s := automatic("codex-worker-model", "c")
	if a, b := WorkerModel(s, offers(models...)), WorkerModel(s, offers(models...)); !reflect.DeepEqual(a, b) {
		t.Errorf("%+v and %+v", a, b)
	}
	if !reflect.DeepEqual(models, given) {
		t.Error("the caller's list was changed")
	}
}

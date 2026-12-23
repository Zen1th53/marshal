package app

import (
	"errors"
	"reflect"
	"strings"
	"testing"

	"github.com/Zen1th53/marshal/internal/autolayer/monitor"
	"github.com/Zen1th53/marshal/internal/marshal"
	"github.com/Zen1th53/marshal/internal/model"
	"github.com/Zen1th53/marshal/internal/settingscatalog"
	"github.com/Zen1th53/marshal/internal/store"
)

func (p decidedSettings) settings() store.MarshalRecord[marshal.Settings] {
	p.t.Helper()
	record, err := p.st.GetMarshalSettings(p.t.Context(), "decided")
	if err != nil {
		p.t.Fatal(err)
	}
	return record
}

// save changes settings, given as key and value in turn, in one commit.
func (p decidedSettings) save(actor string, pairs ...string) store.SettingChange {
	p.t.Helper()
	record := p.settings()
	next := record.Value
	for i := 0; i < len(pairs); i += 2 {
		var err error
		if next, err = settingscatalog.Apply(next, pairs[i], pairs[i+1]); err != nil {
			p.t.Fatal(err)
		}
	}
	_, changes, err := p.st.CommitMarshalSettings(p.t.Context(), "decided", next, record.Revision, actor)
	if err != nil {
		p.t.Fatal(err)
	}
	if len(changes) == 0 {
		return store.SettingChange{}
	}
	return changes[0]
}

func (p decidedSettings) intent(key string) store.SettingIntent {
	p.t.Helper()
	intents, err := p.st.SettingIntents(p.t.Context(), "decided")
	if err != nil {
		p.t.Fatal(err)
	}
	intent, ok := intents.Find(key)
	if !ok {
		p.t.Fatalf("%s is not Marshal's to choose", key)
	}
	return intent
}

func TestSettingsShowThePin(t *testing.T) {
	const key = "rework-limit"
	p := newDecidedSettings(t)
	for _, r := range p.snapshot().Rows {
		if strings.Contains(r.Source, "pinned") {
			t.Fatalf("%s was never chosen: %q", r.Key, r.Source)
		}
	}
	has := func(key, want string) {
		t.Helper()
		if got := p.row(key).Source; !strings.HasSuffix(got, " · "+want) || strings.Count(got, "pinned") != strings.Count(want, "pinned") {
			t.Errorf("%s: %q, want %q", key, got, want)
		}
	}

	p.save("Marshal", key, "3")
	has(key, "pinned: the project has its own saved value")
	p.save("owner", key, "4")
	has(key, "pinned: you set this value")
	// One phrase says whose the value is, not a second one from the log.
	p.decide(key, "2", "synthetic.", func(d *store.SettingDecision) { d.Pin = "saved-value" })
	has(key, "pinned: you set this value · Marshal would choose 2 · why: synthetic. · noted 2026-03-04 05:06 UTC")

	if err := PinSettings(t.Context(), p.st, "decided", "owner", []string{"manual-build-minutes"}, p.settings().Revision); err != nil {
		t.Fatal(err)
	}
	has("manual-build-minutes", "pinned: you chose to keep this value")

	// Settings shows a model and its effort as one row.
	p.save("owner", "opencode-worker-model", "synthetic/large")
	has("opencode-worker-model", "model: pinned: you set this value")
	p.save("owner", "agy-worker-effort", "low")
	has("agy-worker-model", "effort: pinned: you set this value")

	if err := LetMarshalDecide(t.Context(), p.st, "decided", "owner", []string{key}, p.settings().Revision); err != nil {
		t.Fatal(err)
	}
	has(key, "Marshal would choose 2 · why: synthetic. · noted 2026-03-04 05:06 UTC")

	// A value that Marshal chose by itself is not the owner's pin.
	p.save(monitor.Actor, key, "2")
	if got := p.row(key).Source; strings.Contains(got, "pinned") {
		t.Error(got)
	}
}

// Without the evidence no pin is claimed, and every setting stays visible.
func TestSettingsWithoutPinEvidence(t *testing.T) {
	p := newDecidedSettings(t)
	p.save("owner", "rework-limit", "4")
	before := p.snapshot()
	p.exec(`DROP TABLE web_settings_actions`)
	after := p.snapshot()
	if len(after.Rows) != len(before.Rows) || p.row("rework-limit").Effective != "4" || strings.Contains(p.row("rework-limit").Source, "pinned") {
		t.Errorf("%d rows, want %d: %+v", len(after.Rows), len(before.Rows), p.row("rework-limit"))
	}
}

func TestSettingsFirstAnswerStands(t *testing.T) {
	const key = "rework-limit"
	p := newDecidedSettings(t)
	revision := p.settings().Revision
	if err := p.st.AnswerSettingOffer(t.Context(), "decided", "owner", store.SettingAnswerKeep, []string{key}, revision); err != nil {
		t.Fatal(err)
	}
	if err := p.st.AnswerSettingOffer(t.Context(), "decided", "owner", store.SettingAnswerMarshalDecides, []string{key}, revision); !errors.Is(err, model.ErrConflict) {
		t.Errorf("a second screen: %v", err)
	}
	if i := p.intent(key); i.Reason != store.SettingIntentKept {
		t.Error(i)
	}

	// An action shown with older settings does nothing.
	p.save("owner", key, "4")
	if err := LetMarshalDecide(t.Context(), p.st, "decided", "owner", []string{key}, revision); !errors.Is(err, model.ErrConflict) {
		t.Errorf("older settings: %v", err)
	}
	if i := p.intent(key); i.MarshalMayChoose() {
		t.Error(i)
	}
}

func TestSettingActionsAreTheOwnersAlone(t *testing.T) {
	const key = "rework-limit"
	p := newDecidedSettings(t)
	change := p.save(monitor.Actor, key, "4")
	before := p.settings()
	for _, actor := range []string{"", "Marshal", "system", monitor.Actor, "codex", "Owner"} {
		for name, err := range map[string]error{
			"pin":  PinSettings(t.Context(), p.st, "decided", actor, []string{key}, before.Revision),
			"give": LetMarshalDecide(t.Context(), p.st, "decided", actor, []string{key}, before.Revision),
			"undo": func() error {
				_, err := UndoAutomaticSetting(t.Context(), p.st, "decided", actor, change.ID, before.Revision)
				return err
			}(),
		} {
			if !errors.Is(err, settingscatalog.ErrOwnerOnly) {
				t.Errorf("%s as %q: %v", name, actor, err)
			}
		}
	}
	if after := p.settings(); !reflect.DeepEqual(after.Value, before.Value) || after.Revision != before.Revision {
		t.Errorf("%+v, before %+v", after, before)
	}
}

// Undo restores what was saved, not only a value that reads the same.
func TestUndoRestoresTheExactEarlierValue(t *testing.T) {
	type undo struct {
		key, earlier, automatic string // no earlier value: never chosen
	}
	builtin, _ := marshal.DefaultSettings().WorkerDefault("codex")
	cases := []undo{
		{"codex-worker-model", "", "synthetic-model"},
		{"codex-worker-model", builtin, "synthetic-model"},
		{"opencode-worker-model", "", "synthetic/model"},
		{"opencode-worker-model", "none", "synthetic/model"},
		{"review-provider", "", "codex"},
		{"review-provider", "any", "codex"},
		{"review-provider", "claude", "codex"},
		{"final-provider", "", "codex"},
		{"final-provider", "claude", "codex"},
		{"rework-limit", "", "5"},
		{"rework-limit", "0", "5"},
		{"manual-build-minutes", "", "90"},
		{"manual-build-minutes", "60", "90"},
		{"codex-worker-model", "none", "synthetic-model"},
		{"codex-worker-model", "synthetic-earlier", "synthetic-model"},
		{"codex-worker-effort", "none", "low"},
		{"opencode-worker-model", "synthetic/earlier", "synthetic/model"},
	}
	if automaticSetting("global-cap") {
		cases = append(cases, undo{"worker-stall-minutes", "", "40"}, undo{"worker-stall-minutes", "0", "40"},
			undo{"global-cap", "", "2"}, undo{"global-cap", "6", "2"}, undo{"claude-limit", "", "1"},
			undo{"failover-order", "", "claude,codex"}, undo{"infra-failover-streak", "", "3"}, undo{"infra-cooldown-seconds", "0", "30"})
	}
	for _, c := range cases {
		t.Run(c.key+"="+c.earlier, func(t *testing.T) {
			p := newDecidedSettings(t)
			if c.earlier != "" {
				p.save("owner", c.key, c.earlier)
			}
			before := p.settings()
			change := p.save(monitor.Actor, c.key, c.automatic)
			// A later change of another setting stays.
			p.save("owner", "claude-enabled", "off")
			want, err := settingscatalog.Apply(before.Value, "claude-enabled", "off")
			if err != nil {
				t.Fatal(err)
			}
			undone, err := UndoAutomaticSetting(t.Context(), p.st, "decided", "owner", change.ID, p.settings().Revision)
			if err != nil {
				t.Fatal(err)
			}
			after := p.settings()
			if !reflect.DeepEqual(after.Value, want) {
				t.Errorf("got  %+v\nwant %+v", after.Value, want)
			}
			if undone.Old != change.New || undone.New != change.Old || undone.Actor != "owner" || undone.Revision != after.Revision {
				t.Errorf("%+v", undone)
			}
			// The value is the owner's now, so the same change is not made again.
			if i := p.intent(c.key); i.MarshalMayChoose() || i.Reason != store.SettingIntentSet {
				t.Errorf("%+v", i)
			}
			// A repeated undo finds nothing to do.
			if _, err := UndoAutomaticSetting(t.Context(), p.st, "decided", "owner", change.ID, after.Revision); !errors.Is(err, model.ErrConflict) {
				t.Error(err)
			}
		})
	}
}

// A saved form that the history does not show is not guessed.
func TestUndoRefusesWhatItCannotRestore(t *testing.T) {
	for name, c := range map[string]struct{ key, earlier, automatic string }{
		"the Marshal's own provider": {settingscatalog.MarshalModelKey, "", "synthetic-model"},
	} {
		t.Run(name, func(t *testing.T) {
			p := newDecidedSettings(t)
			if c.earlier != "" {
				p.save("owner", c.key, c.earlier)
			}
			change := p.save(monitor.Actor, c.key, c.automatic)
			before := p.settings()
			_, err := UndoAutomaticSetting(t.Context(), p.st, "decided", "owner", change.ID, before.Revision)
			if !errors.Is(err, model.ErrInvalid) || !strings.Contains(err.Error(), "does not show how") {
				t.Error(err)
			}
			if after := p.settings(); !reflect.DeepEqual(after.Value, before.Value) || after.Revision != before.Revision {
				t.Errorf("%+v, before %+v", after, before)
			}
		})
	}
}

// An earlier version did not record how a worker model was saved.
func TestUndoDoesNotGuessFromAnEarlierHistory(t *testing.T) {
	now, err := settingscatalog.Apply(marshal.DefaultSettings(), "codex-worker-model", "synthetic-model")
	if err != nil {
		t.Fatal(err)
	}
	builtin, _ := marshal.DefaultSettings().WorkerDefault("codex")
	for _, saved := range []string{"", settingscatalog.OldSavedDefault} {
		_, err := settingsBefore(now, store.SettingChange{Key: "codex-worker-model", Old: builtin, New: "synthetic-model", OldSaved: saved})
		if (err == nil) != (saved != "") {
			t.Errorf("old saved %q: %v", saved, err)
		}
	}
}

func TestUndoYieldsToANewerDecision(t *testing.T) {
	const key = "rework-limit"
	for name, later := range map[string]func(p decidedSettings, revision *int64){
		"another value": func(p decidedSettings, revision *int64) { p.save("owner", key, "6"); *revision = p.settings().Revision },
		"pinned": func(p decidedSettings, _ *int64) {
			if err := PinSettings(p.t.Context(), p.st, "decided", "owner", []string{key}, p.settings().Revision); err != nil {
				p.t.Fatal(err)
			}
		},
		"shown with older settings": func(p decidedSettings, _ *int64) { p.save("owner", "claude-enabled", "off") },
	} {
		t.Run(name, func(t *testing.T) {
			p := newDecidedSettings(t)
			change := p.save(monitor.Actor, key, "4")
			revision := p.settings().Revision
			later(p, &revision)
			before := p.settings()
			if _, err := UndoAutomaticSetting(t.Context(), p.st, "decided", "owner", change.ID, revision); !errors.Is(err, model.ErrConflict) {
				t.Error(err)
			}
			if after := p.settings(); !reflect.DeepEqual(after.Value, before.Value) || after.Revision != before.Revision {
				t.Errorf("%+v, before %+v", after, before)
			}
		})
	}
	p := newDecidedSettings(t)
	change := p.save("owner", key, "4")
	for _, id := range []string{change.ID, "synthetic-unknown"} {
		if _, err := UndoAutomaticSetting(t.Context(), p.st, "decided", "owner", id, p.settings().Revision); !errors.Is(err, model.ErrInvalid) {
			t.Errorf("%s: %v", id, err)
		}
	}
}

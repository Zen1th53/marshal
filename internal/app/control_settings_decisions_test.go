package app

import (
	"database/sql"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/Zen1th53/marshal/internal/app/control"
	"github.com/Zen1th53/marshal/internal/marshal"
	"github.com/Zen1th53/marshal/internal/model"
	"github.com/Zen1th53/marshal/internal/settingscatalog"
	"github.com/Zen1th53/marshal/internal/store"
)

type decidedSettings struct {
	t    *testing.T
	st   *store.Store
	path string
	root string
}

func newDecidedSettings(t *testing.T) decidedSettings {
	t.Helper()
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("XDG_CONFIG_HOME", home)
	p := decidedSettings{t: t, path: filepath.Join(t.TempDir(), "state.db"), root: t.TempDir()}
	st, err := store.Open(t.Context(), p.path)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })
	if err := st.Migrate(t.Context()); err != nil {
		t.Fatal(err)
	}
	if err := st.InitProject(t.Context(), model.Project{ID: "decided", Repository: "/decided", DefaultBranch: "main", PackVersion: "6.0.0"}); err != nil {
		t.Fatal(err)
	}
	p.st = st
	return p
}

func (p decidedSettings) snapshot() settingscatalog.Snapshot {
	p.t.Helper()
	s, err := readControlSettings(p.t.Context(), p.st, "decided", p.root)
	if err != nil {
		p.t.Fatal(err)
	}
	return s
}

func (p decidedSettings) row(key string) settingscatalog.Row {
	p.t.Helper()
	for _, r := range p.snapshot().Rows {
		if r.Key == key {
			return r
		}
	}
	p.t.Fatalf("%s is not shown", key)
	return settingscatalog.Row{}
}

// decide writes down a synthetic decision about the value in use.
func (p decidedSettings) decide(key, proposed, why string, change func(*store.SettingDecision)) {
	p.t.Helper()
	current := settingValue(p.row(key).Effective)
	d := store.SettingDecision{HostEpoch: "synthetic", At: time.Date(2026, 3, 4, 5, 6, 7, 0, time.UTC), Mode: marshal.WorkModeAuto,
		Scope: "project", Key: key, Stored: current, Effective: current, Rule: "synthetic", RuleVersion: "1", Why: why,
		Outcome: store.SettingDecisionObserved}
	if proposed != "" {
		d.Proposed = settingValue(proposed)
	}
	if change != nil {
		change(&d)
	}
	if _, _, err := p.st.RecordSettingDecision(p.t.Context(), "decided", d); err != nil {
		p.t.Fatal(err)
	}
}

func (p decidedSettings) exec(statement string) {
	p.t.Helper()
	db, err := sql.Open("sqlite", p.path)
	if err != nil {
		p.t.Fatal(err)
	}
	defer db.Close()
	if _, err := db.Exec(statement); err != nil {
		p.t.Fatal(err)
	}
}

func automaticSetting(key string) bool {
	r, ok := settingscatalog.Registered(key)
	return ok && r.Policy.Decider.Automatic()
}

func TestSettingsSayWhatMarshalWouldChoose(t *testing.T) {
	p := newDecidedSettings(t)
	before := p.snapshot()
	for _, r := range before.Rows {
		if strings.Contains(r.Source, "Marshal would") || strings.Contains(r.Source, "unknown, ") {
			t.Fatalf("%s without a decision: %q", r.Key, r.Source)
		}
		if r.Pick != "" || r.PickReason != "" {
			t.Fatalf("%s without a decision: choice %q, why %q", r.Key, r.Pick, r.PickReason)
		}
	}
	plain := map[string]string{}
	for _, r := range before.Rows {
		plain[r.Key] = r.Source
	}

	p.decide("opencode-worker-model", "synthetic-large", "synthetic-large: it is strong.", func(d *store.SettingDecision) {
		d.Rejected = []store.SettingDecisionRejected{{Value: settingValue("synthetic-small"), Reason: "weak-model"}}
	})
	p.decide("opencode-worker-effort", "none", "The provider chooses.", nil)
	p.decide("agy-worker-effort", "", "The models of this provider are not known.", nil)
	const (
		model  = "Marshal would choose synthetic-large · why: synthetic-large: it is strong. · not chosen: synthetic-small (for advice only) · noted 2026-03-04 05:06 UTC"
		effort = "Marshal would choose the same · why: The provider chooses. · noted 2026-03-04 05:06 UTC"
		open   = "Marshal has no choice of its own · why: The models of this provider are not known. · noted 2026-03-04 05:06 UTC"
	)
	want := map[string]string{
		// Settings shows a model and its effort as one row.
		"opencode-worker-model":  " · model: " + model + " · effort: " + effort,
		"opencode-worker-effort": " · " + effort,
		"agy-worker-model":       " · effort: " + open,
		"agy-worker-effort":      " · " + open,
	}
	// The value and its reason alone. Both are empty where Marshal names no value,
	// as for an effort that the provider chooses.
	type pick struct{ value, reason string }
	picks := map[string]pick{
		"opencode-worker-model": {"synthetic-large", "synthetic-large: it is strong."},
	}
	lines := []string{"opencode-worker-effort", "opencode-worker-model", "agy-worker-effort"}
	// The governed edition fixes the limits, so nothing is said about them.
	if automaticSetting("global-cap") {
		// Nobody set it: what the log says about that is out of date.
		p.decide("global-cap", "4", "4 workers: synthetic.", func(d *store.SettingDecision) { d.Pin = "owner-set" })
		want["global-cap"] = " · Marshal would choose 4 · why: 4 workers: synthetic. · noted 2026-03-04 05:06 UTC"
		picks["global-cap"] = pick{"4", "4 workers: synthetic."}
		lines = append(lines, "global-cap")
	} else {
		p.decide("global-cap", "", "This edition fixes the value.", nil)
	}

	after := p.snapshot()
	for i, r := range after.Rows {
		if r.Source != plain[r.Key]+want[r.Key] {
			t.Errorf("%s: %q, want %q", r.Key, r.Source, plain[r.Key]+want[r.Key])
		}
		if got := (pick{r.Pick, r.PickReason}); got != picks[r.Key] {
			t.Errorf("%s: Marshal's choice %+v, want %+v", r.Key, got, picks[r.Key])
		}
		// Only what is said differs: no value, no lock and no next value.
		r.Source, r.Pick, r.PickReason = before.Rows[i].Source, before.Rows[i].Pick, before.Rows[i].PickReason
		if !reflect.DeepEqual(r, before.Rows[i]) {
			t.Errorf("%s changed: %+v, before %+v", r.Key, r, before.Rows[i])
		}
	}
	if after.Revision != before.Revision || after.Preset != before.Preset || !reflect.DeepEqual(after.Changes, before.Changes) {
		t.Errorf("settings changed: %+v, before %+v", after, before)
	}

	report, err := readSettingsReport(t.Context(), p.st, "decided", p.root)
	if err != nil || len(report.Outside) != 0 || len(report.Choices) != len(lines) {
		t.Fatalf("%+v, %v; want %v", report, err, lines)
	}
	for _, key := range lines {
		if !strings.Contains("\n"+strings.Join(report.Choices, "\n"), "\n"+key+" ") {
			t.Errorf("%s is not reported: %v", key, report.Choices)
		}
	}
}

// A reason is not shown beside a value it was not about.
func TestSettingsReasonOfAnEarlierValue(t *testing.T) {
	for name, change := range map[string]func(decidedSettings){
		"changed since": func(p decidedSettings) {
			record, err := p.st.GetMarshalSettings(t.Context(), "decided")
			if err != nil {
				t.Fatal(err)
			}
			next, err := settingscatalog.Apply(record.Value, "opencode-worker-model", "synthetic/other")
			if err != nil {
				t.Fatal(err)
			}
			if _, err := p.st.SetMarshalSettingsAs(t.Context(), "decided", next, record.Revision, "owner"); err != nil {
				t.Fatal(err)
			}
		},
		"other edition": func(p decidedSettings) {
			p.exec(`UPDATE setting_decision_latest SET data_json = json_set(data_json, '$.edition', 'synthetic')`)
		},
	} {
		t.Run(name, func(t *testing.T) {
			p := newDecidedSettings(t)
			p.decide("opencode-worker-model", "synthetic-large", "synthetic reason", nil)
			change(p)
			if got := p.row("opencode-worker-model").Source; strings.Contains(got, "synthetic") || !strings.HasSuffix(got, "unknown, it has not looked at this value yet") {
				t.Error(got)
			}
		})
	}
}

// Notes that cannot be read give "unknown"; a project of an earlier version has
// none, and nothing is said. Every setting stays visible.
func TestSettingsWithANewerOrBrokenLog(t *testing.T) {
	for name, c := range map[string]struct {
		statement string
		state     control.SettingChoiceState
	}{
		"newer version": {`UPDATE setting_decision_latest SET data_json = json_set(data_json, '$.format', 99)`, control.SettingChoiceNewer},
		"damaged":       {`UPDATE setting_decision_latest SET data_json = 'x'`, control.SettingChoiceUnreadable},
		"no log":        {`DROP TABLE setting_decision_latest`, control.SettingChoiceNone},
	} {
		t.Run(name, func(t *testing.T) {
			p := newDecidedSettings(t)
			before := p.snapshot()
			p.decide("opencode-worker-model", "synthetic-large", "synthetic reason", nil)
			p.exec(c.statement)
			after := p.snapshot()
			if len(after.Rows) != len(before.Rows) {
				t.Fatalf("%d rows, want %d", len(after.Rows), len(before.Rows))
			}
			text := control.SettingChoice{State: c.state}.Text()
			for i, r := range after.Rows {
				if r.Effective != before.Rows[i].Effective {
					t.Errorf("%s: %q, want %q", r.Key, r.Effective, before.Rows[i].Effective)
				}
				if c.state == control.SettingChoiceNone {
					if r.Source != before.Rows[i].Source {
						t.Errorf("%s: %q, want %q", r.Key, r.Source, before.Rows[i].Source)
					}
					continue
				}
				if says := strings.Contains(r.Source, text); says != (automaticSetting(r.Key) || strings.HasSuffix(r.Key, "-model")) && r.Source != launchEnvironmentSource {
					t.Errorf("%s: %q", r.Key, r.Source)
				}
			}
			if _, err := readSettingsReport(t.Context(), p.st, "decided", p.root); err != nil {
				t.Error(err)
			}
		})
	}
}

// The Marshal's own model may be saved for another provider: it is not in use,
// and that is not a change since the last look.
func TestSettingsReasonForTheMarshalsOwnModel(t *testing.T) {
	const key = settingscatalog.MarshalModelKey
	stored := store.SettingDecisionValue{State: store.SettingValueSet, Text: "synthetic-model"}
	d := store.SettingDecision{Key: key, Edition: "governed", Stored: stored, Effective: settingValue("provider default"), Proposed: settingValue("provider default")}
	if marshal.ManualSafeguardsOptional {
		d.Edition = "default"
	}
	saved := settingscatalog.Row{Key: key, Value: "synthetic-model", Effective: "synthetic-model"}
	check := func(name string, d store.SettingDecision, row settingscatalog.Row, want string) {
		t.Helper()
		if got := settingChoice(d, row).Text(); got != want {
			t.Errorf("%s: %q, want %q", name, got, want)
		}
	}
	check("saved for another provider", d, saved, "Marshal would leave this to the provider")
	d.Effective = stored
	check("in use", d, saved, "Marshal would leave this to the provider")
	d.Proposed = stored
	check("in use and chosen", d, saved, "Marshal would choose the same")
	check("changed since", d, settingscatalog.Row{Key: key, Value: "another", Effective: "another"},
		"Marshal's own choice: unknown, it has not looked at this value yet")
	d.Stored, d.Effective, d.Proposed = settingValue(""), settingValue("provider default"), settingValue("provider default")
	check("nothing chosen", d, settingscatalog.Row{Key: key, Effective: "provider default"}, "Marshal would choose the same")
}

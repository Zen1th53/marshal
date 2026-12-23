package doctor

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/Zen1th53/marshal/internal/app"
	"github.com/Zen1th53/marshal/internal/marshal"
	"github.com/Zen1th53/marshal/internal/settingscatalog"
	"github.com/Zen1th53/marshal/internal/store"
)

func TestSettingsRow(t *testing.T) {
	for name, c := range map[string]struct {
		report app.SettingsReport
		err    error
		want   Verdict
		says   string
	}{
		"nothing yet":     {want: Pass, says: "no choices of its own yet"},
		"choices":         {report: app.SettingsReport{Choices: []string{"global-cap 12 · synthetic"}}, want: Pass, says: "global-cap 12 · synthetic"},
		"changed outside": {report: app.SettingsReport{Outside: []string{"display-theme"}}, want: Warn, says: "changed outside Marshal: display-theme"},
		"unreadable":      {err: errors.New("synthetic"), want: Warn, says: "could not be read"},
	} {
		row := settingsResult(c.report, c.err)
		if row.Verdict != c.want || !strings.Contains(row.Detail, c.says) {
			t.Errorf("%s: %+v", name, row)
		}
		report := Report{Verdict: Pass}
		reportAdder(&report)(row)
		if report.Verdict != Pass {
			t.Errorf("%s changed the verdict to %s", name, report.Verdict)
		}
	}
}

func TestDoctorSaysWhatMarshalWouldChoose(t *testing.T) {
	config := t.TempDir()
	t.Setenv("HOME", config)
	t.Setenv("XDG_CONFIG_HOME", config)
	repo := doctorRepo(t)
	layout, err := app.Bootstrap(t.Context(), repo.Path())
	if err != nil {
		t.Fatal(err)
	}
	check := func() Report {
		return Check(t.Context(), repo.Path(), Options{Readiness: healthyReadiness(), Lookup: availableTools, Run: successfulProbe})
	}
	if row := check().Check("settings"); row == nil || row.Verdict != Pass {
		t.Fatalf("settings row %+v", row)
	}

	st, err := store.Open(t.Context(), layout.Database)
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	current := store.SettingDecisionValue{State: store.SettingValueSet, Text: "none"}
	if _, _, err := st.RecordSettingDecision(t.Context(), "PROJECT-local", store.SettingDecision{HostEpoch: "synthetic", At: time.Now(),
		Mode: marshal.WorkModeAuto, Scope: "project", Key: "opencode-worker-model", Stored: current, Effective: current,
		Proposed: store.SettingDecisionValue{State: store.SettingValueSet, Text: "synthetic-large"},
		Rule:     "synthetic", RuleVersion: "1", Why: "It is strong.", Outcome: store.SettingDecisionObserved}); err != nil {
		t.Fatal(err)
	}
	preferences, err := settingscatalog.PreferencesPath()
	if err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Dir(preferences), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(preferences, []byte(`{"revision":1,"values":{"display-theme":"light"},"changes":[]}`), 0600); err != nil {
		t.Fatal(err)
	}
	report := check()
	row := report.Check("settings")
	if row == nil || row.Verdict != Warn || !strings.Contains(row.Detail, "display-theme") ||
		!strings.Contains(row.Detail, "opencode-worker-model none · Marshal would choose synthetic-large · why: It is strong.") {
		t.Fatalf("settings row %+v", row)
	}
	if report.Verdict != healthyVerdict {
		t.Errorf("the settings row changed the verdict: %s", report.Verdict)
	}
	if text := report.FormattedText(); !strings.Contains(text, "display-theme") || !strings.Contains(text, "written down: 1; run with --verbose") ||
		strings.Contains(text, "Marshal would choose") {
		t.Error(text)
	}
	report.Verbose = true
	if text := report.FormattedText(); !strings.Contains(text, "Marshal would choose synthetic-large") {
		t.Error(text)
	}
}

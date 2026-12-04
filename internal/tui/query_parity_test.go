package tui

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"sort"
	"testing"
	"time"

	"github.com/Zen1th53/marshal/internal/app"
	"github.com/Zen1th53/marshal/internal/app/control"
	"github.com/Zen1th53/marshal/internal/marshal"
	"github.com/Zen1th53/marshal/internal/model"
	"github.com/Zen1th53/marshal/internal/settingscatalog"
	"github.com/Zen1th53/marshal/internal/store"
	"github.com/Zen1th53/marshal/internal/viewdata"
)

// legacySettingsView freezes the pre-facade collection order, including file
// preferences and machine policy, independently of the app query implementation.
func legacySettingsView(ctx context.Context, st *store.Store, projectID, root string) (settingscatalog.Snapshot, error) {
	rec, err := st.GetMarshalSettings(ctx, projectID)
	if err != nil {
		return settingscatalog.Snapshot{}, err
	}
	changes, err := st.MarshalSettingsChanges(ctx, projectID)
	if err != nil {
		return settingscatalog.Snapshot{}, err
	}
	rows := settingscatalog.Rows(rec.Value, rec.Revision)
	active, err := st.HasActiveGoalOrRun(ctx, projectID)
	if err != nil {
		return settingscatalog.Snapshot{}, err
	}
	for i := range rows {
		if active && rows[i].Key == "work-mode" {
			rows[i].LockedReason = marshal.ErrWorkModeLocked.Error()
		}
	}
	telemetry, _ := app.TelemetryChoice(root)
	telemetryValue := fmt.Sprint(telemetry)
	rows = append(rows, settingscatalog.Row{Key: "telemetry", Value: telemetryValue, Effective: telemetryValue, Next: telemetryValue, Scope: "machine", Source: "cloud telemetry state and environment", Applies: "this launch", Help: "marshal telemetry enable|disable; cloud endpoint off keeps telemetry off."})

	rows = append(rows, app.SettingsPolicies()...)
	preference, err := st.GetUltraExecutionPreference(ctx, projectID)
	if err != nil {
		return settingscatalog.Snapshot{}, err
	}
	raw := "default"
	if preference != nil {
		raw = fmt.Sprint(*preference)
	}
	rows = append(rows, settingscatalog.Row{Key: "ultra-execution", Value: raw, Next: raw, Scope: "project execution preference", Source: "saved project preference", Applies: "next admission", Help: "Entitlement is checked independently; running workers drain under their admitted policy."})
	path, err := settingscatalog.PreferencesPath()
	if err != nil {
		return settingscatalog.Snapshot{}, err
	}
	prefs, err := settingscatalog.ReadPreferences(path)
	if err != nil {
		return settingscatalog.Snapshot{}, err
	}
	rows = append(rows, settingscatalog.UserRows(prefs, os.Getenv)...)
	for _, c := range prefs.Changes {
		changes = append(changes, store.SettingChange{ID: c.ID, Revision: c.Revision, Key: c.Key, Old: c.Old, New: c.New, Actor: c.Actor, At: c.At})
	}
	for _, key := range []string{"notifications", "memory-channel", "session-import"} {
		path, _ := projectFileSetting(root, key)
		p, err := settingscatalog.ReadScopedPreference(path, key)
		if err != nil {
			return settingscatalog.Snapshot{}, err
		}
		value := settingscatalog.Preference(p, key)
		help := ""
		if key == "session-import" {
			help = "Launch preference only; provider history still requires its read grant."
		}
		rows = append(rows, settingscatalog.Row{Key: key, Value: value, Effective: value, Next: value, Scope: "project file", Source: "project file or default", Applies: "next chat or launch", Help: help})
		for _, c := range p.Changes {
			changes = append(changes, store.SettingChange{ID: c.ID, Revision: c.Revision, Key: key, Old: c.Old, New: c.New, Actor: c.Actor, At: c.At})
		}
	}
	sort.SliceStable(changes, func(i, j int) bool { return changes[i].At.After(changes[j].At) })
	if len(changes) > 100 {
		changes = changes[:100]
	}
	return settingscatalog.Snapshot{Revision: rec.Revision, Preset: settingscatalog.PresetFor(rec.Value), Rows: rows, Changes: changes}, nil
}
func TestQueryCollectorsSavedFixtureParity(t *testing.T) {
	st, w, ctx := newControlWorkspace(t)
	var fixture struct {
		Run     marshal.Run
		Profile model.HarnessProfile
		Memory  model.MemoryRecordV2
		Goal    model.GoalContract
	}
	raw, err := os.ReadFile("../app/testdata/control_queries.json")
	if err != nil {
		t.Fatal(err)
	}
	if err = json.Unmarshal(raw, &fixture); err != nil {
		t.Fatal(err)
	}
	fixture.Run.Settings = marshal.DefaultSettings()
	fixture.Memory.ProjectID = controlProjectID
	fixture.Memory.ScopeID = controlProjectID
	fixture.Goal.ProjectID = controlProjectID
	fixture.Goal.SessionID = w.sessionID
	for _, e := range []error{st.SaveMarshalState(ctx, controlProjectID, "run-queries", fixture.Run, 0, nil, nil, 0), st.SaveHarnessProfile(ctx, fixture.Profile), st.WriteMemoryV2(ctx, fixture.Memory), st.SaveGoalContract(ctx, fixture.Goal, 0)} {
		if e != nil {
			t.Fatal(e)
		}
	}
	equal := func(label string, old, new any, oldErr, newErr error) {
		t.Helper()
		if !reflect.DeepEqual(old, new) || (oldErr == nil) != (newErr == nil) || oldErr != nil && oldErr.Error() != newErr.Error() {
			t.Fatalf("%s parity:\nold %#v (%v)\nnew %#v (%v)", label, old, oldErr, new, newErr)
		}
	}
	mo, oe := st.MemoryOverview(ctx, controlProjectID, memoryOverviewLimits)
	mn, ne := (workspaceMemory{w}).MemoryOverview(ctx)
	equal("memory", mo, mn, oe, ne)
	ro, oe := st.GetMemoryV2(ctx, controlProjectID, fixture.Memory.ID)
	rn, ne := (workspaceMemory{w}).MemoryRecord(ctx, fixture.Memory.ID)
	equal("memory evidence", ro, rn, oe, ne)
	po, oe := st.ProviderOverview(ctx, controlProjectID, time.Now())
	pn, ne := (workspaceProviders{w}).ProviderOverview(ctx)
	equal("providers", po, pn, oe, ne)
	plo, oe := st.PlanOverview(ctx, "run-queries")
	pln, ne := w.planSrc().PlanOverview(ctx, "run-queries")
	equal("plan", plo, pln, oe, ne)
	vo, oe := st.VerifyOverview(ctx, "run-queries")
	vn, ne := (workspaceVerify{w}).VerifyOverview(ctx, "run-queries")
	equal("verify", vo, vn, oe, ne)
	so, oe := st.SecurityOverview(ctx, controlProjectID, "run-queries")
	sn, ne := (workspaceSecurity{w}).SecurityOverview(ctx, controlProjectID, "run-queries")
	equal("security", so, sn, oe, ne)
	goa, oe := st.GetActiveGoalContract(ctx, w.sessionID)
	gn, ne := w.goalStore().GetActiveGoalContract(ctx, w.sessionID)
	equal("goal", goa, gn, oe, ne)
	root := t.TempDir()
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	if _, err = settingscatalog.WriteScopedPreference(filepath.Join(root, ".marshal", "notify"), "notifications", "off", "owner"); err != nil {
		t.Fatal(err)
	}
	if _, err = settingscatalog.WriteScopedPreference(filepath.Join(root, ".marshal", "inject-channel"), "memory-channel", "prompt", "owner"); err != nil {
		t.Fatal(err)
	}
	settingsOld, oe := legacySettingsView(ctx, st, controlProjectID, root)
	settingsNew, ne := readSettingsView(ctx, st, controlProjectID, root)
	equal("settings", settingsOld, settingsNew, oe, ne)
	if formatSettingsView(settingsOld.Rows, settingsOld.Changes) != formatSettingsView(settingsNew.Rows, settingsNew.Changes) {
		t.Fatal("settings rendered output changed")
	}
}

type recordingSnapshotClient struct{ queries []control.Query }

func (c *recordingSnapshotClient) Snapshot(_ context.Context, q control.Query) (control.Snapshot, error) {
	c.queries = append(c.queries, q)
	return control.Snapshot{PlanOverview: viewdata.PlanOverview{RunID: "fixture"}}, nil
}
func TestQueryReaderUsesSnapshotInterface(t *testing.T) {
	c := &recordingSnapshotClient{}
	got, err := (queryReader{c}).PlanOverview(t.Context(), control.PlanOverview{RunID: "fixture"})
	if err != nil || got.RunID != "fixture" || len(c.queries) != 1 {
		t.Fatalf("snapshot dispatch: %+v %v", got, err)
	}
}

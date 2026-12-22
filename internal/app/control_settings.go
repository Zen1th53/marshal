package app

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"github.com/Zen1th53/marshal/internal/bugreport"
	"github.com/Zen1th53/marshal/internal/crashsend"
	"github.com/Zen1th53/marshal/internal/marshal"
	"github.com/Zen1th53/marshal/internal/settingscatalog"
	"github.com/Zen1th53/marshal/internal/statepath"
	"github.com/Zen1th53/marshal/internal/store"
)

func readControlSettings(ctx context.Context, st *store.Store, projectID, root string) (settingscatalog.Snapshot, error) {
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
	telemetry, _ := TelemetryChoice(root)
	telemetryValue := fmt.Sprint(telemetry)
	rows = append(rows, settingscatalog.Row{Key: "telemetry", Value: telemetryValue, Effective: telemetryValue, Next: telemetryValue, Scope: "machine", Source: "cloud telemetry state and environment", Applies: "this launch", Help: "marshal telemetry enable|disable; cloud endpoint off keeps telemetry off."})

	rows = append(rows, SettingsPolicies()...)
	path, err := settingscatalog.PreferencesPath()
	if err != nil {
		return settingscatalog.Snapshot{}, err
	}
	prefs, err := settingscatalog.ReadPreferences(path)
	if err != nil {
		return settingscatalog.Snapshot{}, err
	}
	userRows := settingscatalog.UserRows(prefs, os.Getenv)
	for i := range userRows {
		// A value set for this launch is not the one in the file.
		if userRows[i].Source != "launch environment" {
			nameOutsideChange(&userRows[i], prefs)
		}
	}
	if dir, err := bugreport.Dir(); err == nil {
		for i := range userRows {
			if userRows[i].Key == settingscatalog.CrashReportsKey {
				userRows[i].NotDelivered = strings.Join(crashsend.New(dir, "").Undelivered(true), " ")
			}
		}
	}
	rows = append(rows, userRows...)
	changes = append(changes, prefs.DisplayChanges()...)
	for _, key := range []string{"notifications", "memory-channel", "session-import"} {
		path, _ := controlProjectFileSetting(root, key)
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
		nameOutsideChange(&rows[len(rows)-1], p)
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

// nameOutsideChange says where a value came from when Marshal did not save it.
func nameOutsideChange(row *settingscatalog.Row, saved settingscatalog.Preferences) {
	if store.CheckSavedSetting(saved, row.Key) == store.SettingChangedOutside {
		row.Source = string(store.SettingChangedOutside) + "; set it again to confirm it"
	}
}

func controlProjectFileSetting(root, key string) (string, bool) {
	switch key {
	case "notifications":
		return filepath.Join(root, statepath.DirName, "notify"), true
	case "memory-channel":
		return filepath.Join(root, statepath.DirName, "inject-channel"), true
	case "session-import":
		return filepath.Join(root, ".marshal", "session-import"), true
	}
	return "", false
}

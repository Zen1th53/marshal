package app

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"github.com/Zen1th53/marshal/internal/app/control"
	"github.com/Zen1th53/marshal/internal/bugreport"
	"github.com/Zen1th53/marshal/internal/crashsend"
	"github.com/Zen1th53/marshal/internal/marshal"
	"github.com/Zen1th53/marshal/internal/settingscatalog"
	"github.com/Zen1th53/marshal/internal/statepath"
	"github.com/Zen1th53/marshal/internal/store"
)

const (
	launchEnvironmentSource = "launch environment" // as the settings catalogue writes it
	changedOutsideSource    = string(store.SettingChangedOutside) + "; set it again to confirm it"
)

// readControlSettings is what Settings shows. Beside the source of a value it
// says whether it is pinned, and what Marshal would choose and why; nothing
// there can be applied.
func readControlSettings(ctx context.Context, st *store.Store, projectID, root string) (settingscatalog.Snapshot, error) {
	snapshot, err := readSettingRows(ctx, st, projectID, root)
	if err != nil {
		return settingscatalog.Snapshot{}, err
	}
	choices, err := settingChoices(ctx, st, projectID, snapshot.Rows)
	if err != nil {
		return settingscatalog.Snapshot{}, err
	}
	pins, known, err := settingPins(ctx, st, projectID, snapshot.Changes)
	if err != nil {
		return settingscatalog.Snapshot{}, err
	}
	describe := func(key string) string {
		choice := choices[key]
		if known[key] {
			// The log says whose the value was at the last look; this is now.
			choice.Owner = ""
		}
		pin, text := pins[key], choice.Text()
		if pin != "" && text != "" {
			return pin + " · " + text
		}
		return pin + text
	}
	for i := range snapshot.Rows {
		row := &snapshot.Rows[i]
		if choice := choices[row.Key]; choice.State == control.SettingChoiceMade && choice.Value != "" {
			row.Pick, row.PickReason = choice.Value, choice.Why
		}
		text := describe(row.Key)
		// Settings shows a model and its effort as one row, the model's.
		if provider, ok := strings.CutSuffix(row.Key, "-model"); ok {
			effort := describe(provider + "-effort")
			if text != "" && (effort != "" || pins[row.Key] != "") {
				text = "model: " + text
			}
			if effort != "" {
				if text != "" {
					text += " · "
				}
				text += "effort: " + effort
			}
		}
		if text != "" {
			row.Source += " · " + text
		}
	}
	return snapshot, nil
}

// SettingsReport says in plain lines what Marshal would choose, for a place
// without the settings list, such as doctor.
type SettingsReport struct {
	// Outside names the settings that something other than Marshal changed.
	Outside []string
	// Choices has one line for each setting that Marshal has looked at.
	Choices []string
	// Pinned has one line for each value that counts as the owner's own.
	Pinned []string
}

// ReadSettingsReport reads the settings and the decision log of the project
// whose state is in st. It writes nothing.
func ReadSettingsReport(ctx context.Context, st *store.Store, root string) (SettingsReport, error) {
	return readSettingsReport(ctx, st, localProjectID, root)
}

func readSettingsReport(ctx context.Context, st *store.Store, projectID, root string) (SettingsReport, error) {
	snapshot, err := readSettingRows(ctx, st, projectID, root)
	if err != nil {
		return SettingsReport{}, err
	}
	choices, err := settingChoices(ctx, st, projectID, snapshot.Rows)
	if err != nil {
		return SettingsReport{}, err
	}
	pins, known, err := settingPins(ctx, st, projectID, snapshot.Changes)
	if err != nil {
		return SettingsReport{}, err
	}
	var out SettingsReport
	for _, row := range snapshot.Rows {
		if row.Source == changedOutsideSource {
			out.Outside = append(out.Outside, row.Key)
		}
		value := row.Effective
		if value == "" {
			value = "not set"
		}
		if pins[row.Key] != "" {
			out.Pinned = append(out.Pinned, row.Key+" "+value+" · "+pins[row.Key])
		}
		choice := choices[row.Key]
		if known[row.Key] {
			// The log says whose the value was at the last look; the pin is now.
			choice.Owner = ""
		}
		if text := choice.Text(); text != "" {
			out.Choices = append(out.Choices, row.Key+" "+value+" · "+text)
		}
	}
	return out, nil
}

// settingChoices reads the latest decision for each shown setting that Marshal
// may choose. A log that cannot be read gives "unknown" and hides no setting.
func settingChoices(ctx context.Context, st *store.Store, projectID string, rows []settingscatalog.Row) (map[string]control.SettingChoice, error) {
	unknown := control.SettingChoiceNone
	latest, err := st.LatestSettingDecisions(ctx, projectID)
	switch {
	case ctx.Err() != nil:
		return nil, ctx.Err()
	case errors.Is(err, store.ErrSettingDecisionFormat):
		unknown = control.SettingChoiceNewer
	case err != nil:
		unknown = control.SettingChoiceUnreadable
	}
	decisions := map[string]store.SettingDecision{}
	for _, d := range latest {
		if before, ok := decisions[d.Key]; !ok || d.Seq > before.Seq {
			decisions[d.Key] = d
		}
	}
	automatic := map[string]bool{}
	for _, r := range settingscatalog.Registry() {
		automatic[r.Key] = r.Policy.Decider.Automatic()
	}
	out := map[string]control.SettingChoice{}
	for _, row := range rows {
		// A value that the edition or this launch fixes leaves nothing to choose.
		if !automatic[row.Key] || row.Source == launchEnvironmentSource {
			continue
		}
		if unknown != control.SettingChoiceNone {
			out[row.Key] = control.SettingChoice{Key: row.Key, State: unknown}
		} else if d, ok := decisions[row.Key]; ok {
			out[row.Key] = settingChoice(d, row)
		}
	}
	return out, nil
}

// settingChoice copies a decision for display. Its reason is about the value
// that was in use then, so it is not shown beside another one.
func settingChoice(d store.SettingDecision, row settingscatalog.Row) control.SettingChoice {
	c := control.SettingChoice{Key: d.Key}
	edition := "governed"
	if marshal.ManualSafeguardsOptional {
		edition = "default"
	}
	same := d.Effective.State == store.SettingValueUnknown || d.Effective.Text == row.Effective
	ownModel := row.Key == settingscatalog.MarshalModelKey || row.Key == settingscatalog.MarshalEffortKey
	if ownModel && d.Stored.State != store.SettingValueUnknown {
		// A choice made for another provider is saved but not in use.
		same = d.Stored.Text == row.Value
	}
	if d.Edition != edition || !same {
		c.State = control.SettingChoiceOutdated
		return c
	}
	c.State, c.Why, c.Owner, c.At = control.SettingChoiceOpen, d.Why, d.Pin, d.At
	if d.Proposed.State == store.SettingValueSet || d.Proposed.State == store.SettingValueUnset {
		c.State, c.Value = control.SettingChoiceMade, d.Proposed.Text
		c.Same = d.Proposed == d.Effective
		if ownModel {
			c.Same = d.Proposed.Text == row.Effective // what the owner sees beside it
		}
		if settingscatalog.IsWorkerDefaultKey(d.Key) && c.Value == "none" || ownModel && c.Value == "provider default" {
			c.Value = ""
			c.Same = c.Same || d.Effective.State == store.SettingValueUnset
		}
	}
	for _, r := range d.Rejected {
		c.PassedOver = append(c.PassedOver, control.SettingPassedOver{Value: r.Value.Text, Reason: r.Reason})
	}
	return c
}

func readSettingRows(ctx context.Context, st *store.Store, projectID, root string) (settingscatalog.Snapshot, error) {
	rec, err := st.GetMarshalSettings(ctx, projectID)
	if err != nil {
		return settingscatalog.Snapshot{}, err
	}
	changes, err := st.MarshalSettingsChanges(ctx, projectID)
	if err != nil && !errors.Is(err, store.ErrSettingsHistory) {
		return settingscatalog.Snapshot{}, err
	}
	rows := settingscatalog.Rows(rec.Value, rec.Revision)
	active, err := st.HasActiveGoalOrRun(ctx, projectID)
	if err != nil {
		return settingscatalog.Snapshot{}, err
	}
	autoLocked := false
	if marshal.AutoLocked() {
		// Manual is the only choice, so there is nothing to change once a new
		// project has taken it.
		asks, err := st.ProjectNeedsWorkModeChoice(ctx, projectID)
		if err != nil {
			return settingscatalog.Snapshot{}, err
		}
		autoLocked = !asks
	}
	for i := range rows {
		rows[i].Empty = rows[i].Value == "" && rows[i].Effective == ""
		if rows[i].Key != "work-mode" {
			continue
		}
		if autoLocked {
			rows[i].LockedReason = marshal.AutoLockedText
		} else if active {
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
		if userRows[i].Source != launchEnvironmentSource {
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
		row.Source = changedOutsideSource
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

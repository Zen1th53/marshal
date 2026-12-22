package store

import (
	"strings"

	"github.com/Zen1th53/marshal/internal/settingscatalog"
)

// SettingIntegrity says whether a setting kept in a file still has the value
// Marshal last wrote for it. Settings files are ordinary files, so a program or
// an editor can change them. Marshal then keeps using the file, but such a
// value is not a choice the owner made in Marshal.
type SettingIntegrity string

const (
	// SettingUnsaved means nothing is saved: the default applies.
	SettingUnsaved SettingIntegrity = "unsaved"
	// SettingRecorded means the value matches Marshal's latest record of it.
	SettingRecorded SettingIntegrity = "recorded"
	// SettingChangedOutside means the value was changed, added or removed
	// without Marshal.
	SettingChangedOutside SettingIntegrity = "changed outside Marshal"
	// SettingUnverified means the record needed to tell is not there. It is
	// neither a sign of an outside change nor proof of the owner's choice.
	SettingUnverified SettingIntegrity = "unverified"
)

// preferenceHistory is how many changes a settings file keeps.
const preferenceHistory = 100

// CheckSavedSetting compares a setting in a settings file with the change
// records Marshal keeps in the same file. It reads and writes nothing else.
// Saving the setting again in Marshal, with any value, settles an outside
// change.
//
// It detects edits; it does not prevent them. It cannot see that the whole file
// was deleted or replaced by an older copy, or that a matching record was
// written along with the value.
func CheckSavedSetting(p settingscatalog.Preferences, key string) SettingIntegrity {
	r, known := settingscatalog.Registered(key)
	if known && r.Place == settingscatalog.PlaceProjectFile && p.Revision == 0 && len(p.Changes) == 0 {
		// Earlier versions kept one plain word in these files, without a record.
		if _, saved := p.Values[key]; saved {
			return SettingUnverified
		}
		return SettingUnsaved
	}
	if known && r.Key == settingscatalog.CodexHomeKey {
		return checkSavedCodexHome(p)
	}
	value, saved := p.Values[key]
	recorded, found := recordedValues(p)[key]
	switch {
	case found && saved && value == recorded:
		return SettingRecorded
	case found:
		return SettingChangedOutside
	case !saved:
		return SettingUnsaved
	case recordsWereCut(p):
		return SettingUnverified
	}
	return SettingChangedOutside
}

// checkSavedCodexHome compares the chosen home. Each home has an on/off record
// of its own, and only the one in use matters.
func checkSavedCodexHome(p settingscatalog.Preferences) SettingIntegrity {
	const prefix = settingscatalog.CodexHomeKey + ":"
	recorded := recordedValues(p)
	chosen := settingscatalog.CodexHomePreference(p)
	expected := settingscatalog.CodexHomePreference(settingscatalog.Preferences{Values: recorded, Changes: p.Changes})
	_, found := recorded[prefix+chosen]
	if chosen != expected {
		if !found && p.Values[prefix+chosen] == "on" && recordsWereCut(p) {
			return SettingUnverified
		}
		return SettingChangedOutside
	}
	for key := range recorded {
		if strings.HasPrefix(key, prefix) {
			return SettingRecorded
		}
	}
	return SettingUnsaved
}

// recordedValues is what the settings would be from Marshal's records alone.
func recordedValues(p settingscatalog.Preferences) map[string]string {
	values := map[string]string{}
	for _, c := range p.Changes {
		values[c.Key] = c.New
	}
	return values
}

// recordsWereCut reports that Marshal itself dropped the oldest records, so a
// value may be the owner's without a record.
func recordsWereCut(p settingscatalog.Preferences) bool {
	return len(p.Changes) >= preferenceHistory && p.Revision > int64(len(p.Changes))
}

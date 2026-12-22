package app

import (
	"context"

	"github.com/Zen1th53/marshal/internal/settingscatalog"
	"github.com/Zen1th53/marshal/internal/store"
)

// SettingStanding says whose the value of one setting is in this project.
type SettingStanding struct {
	Key    string
	Place  settingscatalog.Place
	Holder store.SettingHolder
	Reason store.SettingIntentReason
}

// SettingsUpgrade is what an existing project brings to automatic settings.
type SettingsUpgrade struct {
	// Revision of the project settings; an answer names it again.
	Revision int64
	Settings []SettingStanding
	// Offer lists the project settings to ask the owner about: nothing shows
	// a choice and the owner was not asked yet. Until they answer, every
	// value stays as it is.
	Offer []string
}

// ReadSettingsUpgrade sorts every setting that Marshal could choose into the
// owner's and the undecided ones. It writes nothing and changes no value, so it
// can run at every start. Launch variables such as MARSHAL_REDUCED_MOTION hold
// for one launch and are not read as a choice.
func ReadSettingsUpgrade(ctx context.Context, st *store.Store, projectID, root string) (SettingsUpgrade, error) {
	intents, err := st.SettingIntents(ctx, projectID)
	if err != nil {
		return SettingsUpgrade{}, err
	}
	out := SettingsUpgrade{Revision: intents.Revision}
	for _, i := range intents.Settings {
		out.Settings = append(out.Settings, SettingStanding{Key: i.Key, Place: settingscatalog.PlaceProject, Holder: i.Holder, Reason: i.Reason})
		if i.Holder == store.SettingUndecided && !i.Offered {
			out.Offer = append(out.Offer, i.Key)
		}
	}
	for _, r := range settingscatalog.Registry() {
		if !r.Policy.Decider.Automatic() {
			continue
		}
		var path string
		switch r.Place {
		case settingscatalog.PlaceUser:
			// Without a path the file cannot be read either.
			path, _ = settingscatalog.PreferencesPath()
		case settingscatalog.PlaceProjectFile:
			path, _ = controlProjectFileSetting(root, r.Key)
		default:
			continue
		}
		s := SettingStanding{Key: r.Key, Place: r.Place, Holder: store.SettingHeldByOwner, Reason: store.SettingIntentUnreadable}
		if path != "" {
			s.Holder, s.Reason = preferenceStanding(path, r.Key)
		}
		out.Settings = append(out.Settings, s)
	}
	return out, nil
}

// preferenceStanding reads a preference file. It holds only what somebody
// saved, so a value in it is a choice even when it equals the default. These
// settings are not offered: an answer of one project cannot decide for all.
func preferenceStanding(path, key string) (store.SettingHolder, store.SettingIntentReason) {
	p, err := settingscatalog.ReadScopedPreference(path, key)
	if err != nil {
		return store.SettingHeldByOwner, store.SettingIntentUnreadable
	}
	if _, saved := p.Values[key]; saved {
		return store.SettingHeldByOwner, store.SettingIntentSaved
	}
	return store.SettingUndecided, store.SettingIntentNone
}

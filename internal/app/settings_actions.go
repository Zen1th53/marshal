package app

import (
	"context"
	"fmt"
	"reflect"

	"github.com/Zen1th53/marshal/internal/autolayer/monitor"
	"github.com/Zen1th53/marshal/internal/marshal"
	"github.com/Zen1th53/marshal/internal/model"
	"github.com/Zen1th53/marshal/internal/settingscatalog"
	"github.com/Zen1th53/marshal/internal/store"
)

// What the owner can do about a setting that Marshal may choose: pin it, give it
// back, or undo an automatic change. The actor must come from the authenticated
// caller, and the revision is the one the settings were shown with: when they
// changed meanwhile, nothing happens and the error is a model.ErrConflict.

// PinSettings keeps the values in use. Marshal then leaves these settings alone.
func PinSettings(ctx context.Context, st *store.Store, projectID, actor string, keys []string, revision int64) error {
	return st.SetSettingIntent(ctx, projectID, actor, store.SettingAnswerKeep, keys, revision)
}

// LetMarshalDecide gives settings back to Marshal. Their values stay until a
// rule chooses others, and no rule does that yet: do not offer it before one does.
func LetMarshalDecide(ctx context.Context, st *store.Store, projectID, actor string, keys []string, revision int64) error {
	return st.SetSettingIntent(ctx, projectID, actor, store.SettingAnswerMarshalDecides, keys, revision)
}

// UndoAutomaticSetting puts back the value a setting had before Marshal changed
// it. The change is named by its ID from the settings history. The earlier value
// is then the owner's, so Marshal does not make the same change again.
func UndoAutomaticSetting(ctx context.Context, st *store.Store, projectID, actor, changeID string, revision int64) (store.SettingChange, error) {
	var none store.SettingChange
	if actor != "owner" {
		return none, &ownerOnlyAction{"Only the owner can undo a change of a setting."}
	}
	changes, err := st.MarshalSettingsChanges(ctx, projectID)
	if err != nil {
		return none, err
	}
	key := ""
	for _, c := range changes {
		if c.ID == changeID {
			key = c.Key
		}
	}
	intents, err := st.SettingIntents(ctx, projectID)
	if err != nil {
		return none, err
	}
	intent, ok := intents.Find(key)
	if !ok {
		return none, fmt.Errorf("%w: there is no automatic change to undo", model.ErrInvalid)
	}
	record, err := st.GetMarshalSettings(ctx, projectID)
	if err != nil {
		return none, err
	}
	if record.Revision != revision || intents.Revision != revision {
		return none, fmt.Errorf("%w: the settings changed meanwhile, so nothing was undone", model.ErrConflict)
	}
	value, err := settingscatalog.Get(record.Value, key)
	if err != nil {
		return none, err
	}
	change, err := monitor.Undoable(changeID, intent, value, changes)
	if err != nil {
		return none, err
	}
	earlier, err := settingsBefore(record.Value, change)
	if err != nil {
		return none, err
	}
	// The commit compares the revision again, in its own transaction.
	_, made, err := st.CommitMarshalSettings(ctx, projectID, earlier, revision, actor)
	if err != nil {
		return none, err
	}
	for _, c := range made {
		if c.Key == change.Key {
			return c, nil
		}
	}
	return none, fmt.Errorf("undo of %s left no change in the history", change.Key)
}

// settingsBefore returns the settings with the changed one as it was saved
// before. The history holds the value as it reads, and that can stand for two
// saved forms: a worker model that was never chosen reads like the same model
// chosen by name. Which one it was is known only from a change that says so.
func settingsBefore(now marshal.Settings, change store.SettingChange) (marshal.Settings, error) {
	unknown := fmt.Errorf("%w: the history does not show how %s was saved before, so it was not undone; set the value you want", model.ErrInvalid, change.Key)
	if change.Key == settingscatalog.MarshalModelKey || change.Key == settingscatalog.MarshalEffortKey {
		// These hold for one provider, and the history does not name it.
		return now, unknown
	}
	if change.Key == "review-provider" && change.Old == "" {
		// Never chosen. The catalogue has no word that saves this form.
		now.ReviewProvider = ""
		return now, nil
	}
	forms := []string{change.Old, "default", marshal.WorkerDefaultNone}
	var never *marshal.Settings // as it is without an entry of its own
	switch change.OldSaved {
	case settingscatalog.OldSavedDefault:
		forms = []string{"default"}
	case settingscatalog.OldSavedOwn:
		if s, err := settingscatalog.Apply(now, change.Key, "default"); err == nil {
			never = &s
		}
	}
	var found []marshal.Settings
	for _, form := range forms {
		next, err := settingscatalog.Apply(now, change.Key, form)
		if err != nil {
			continue
		}
		if value, err := settingscatalog.Get(next, change.Key); err != nil || value != change.Old {
			continue
		}
		if never != nil && reflect.DeepEqual(*never, next) {
			continue
		}
		if len(found) == 0 || !reflect.DeepEqual(found[0], next) {
			found = append(found, next)
		}
	}
	if len(found) != 1 {
		return now, unknown
	}
	return found[0], nil
}

// ownerOnlyAction is a refusal in one sentence, like those of the store.
type ownerOnlyAction struct{ text string }

func (e *ownerOnlyAction) Error() string { return e.text }

func (e *ownerOnlyAction) Is(target error) bool {
	return target == model.ErrInvalid || target == settingscatalog.ErrOwnerOnly
}

// settingPins says for each project setting that is the owner's why it is
// pinned. Known lists the settings that could be read; for the others nothing
// is said.
func settingPins(ctx context.Context, st *store.Store, projectID string, changes []store.SettingChange) (pins map[string]string, known map[string]bool, err error) {
	pins, known = map[string]string{}, map[string]bool{}
	intents, err := st.SettingIntents(ctx, projectID)
	if err != nil {
		// The settings themselves were read, so they stay visible.
		return pins, known, ctx.Err()
	}
	for _, intent := range intents.Settings {
		known[intent.Key] = true
		if monitor.Pinned(intent, changes) {
			pins[intent.Key] = settingPinWords[intent.Reason]
		}
	}
	return pins, known, nil
}

var settingPinWords = map[store.SettingIntentReason]string{
	store.SettingIntentKept:       "pinned: you chose to keep this value",
	store.SettingIntentSet:        "pinned: you set this value",
	store.SettingIntentSaved:      "pinned: the project has its own saved value",
	store.SettingIntentUnreadable: "pinned: it is not known who set this value, so it counts as yours",
}

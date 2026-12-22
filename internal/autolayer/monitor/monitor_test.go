package monitor

import (
	"errors"
	"testing"

	"github.com/Zen1th53/marshal/internal/model"
	"github.com/Zen1th53/marshal/internal/settingscatalog"
	"github.com/Zen1th53/marshal/internal/store"
)

func TestUndoable(t *testing.T) {
	automatic := settingscatalog.Change{ID: "synthetic-2", Revision: 2, Key: "global-cap", Old: "4", New: "2", Actor: Actor}
	other := settingscatalog.Change{ID: "synthetic-9", Revision: 9, Key: "rework-limit", Old: "2", New: "3", Actor: "owner"}
	earlier := settingscatalog.Change{ID: "synthetic-1", Revision: 1, Key: "global-cap", Old: "0", New: "4", Actor: "owner"}
	saved := store.SettingIntent{Key: "global-cap", Holder: store.SettingHeldByOwner, Reason: store.SettingIntentSaved}
	with := func(c settingscatalog.Change, change func(*settingscatalog.Change)) settingscatalog.Change {
		change(&c)
		return c
	}
	intent := func(reason store.SettingIntentReason) store.SettingIntent {
		return store.SettingIntent{Key: "global-cap", Holder: store.SettingHeldByOwner, Reason: reason}
	}
	for name, c := range map[string]struct {
		intent  store.SettingIntent
		value   string
		changes []settingscatalog.Change
		want    error
		pinned  bool
	}{
		"latest":                {saved, "2", []settingscatalog.Change{other, automatic, earlier}, nil, false},
		"any order":             {saved, "2", []settingscatalog.Change{earlier, automatic, other}, nil, false},
		"back at the default":   {store.SettingIntent{Key: "global-cap", Holder: store.SettingUndecided}, "2", []settingscatalog.Change{automatic}, nil, false},
		"not in the history":    {saved, "2", []settingscatalog.Change{other, earlier}, model.ErrConflict, true},
		"changed by the owner":  {intent(store.SettingIntentSet), "3", []settingscatalog.Change{automatic, {ID: "synthetic-3", Revision: 3, Key: "global-cap", Old: "2", New: "3", Actor: "owner"}}, model.ErrConflict, true},
		"changed automatically": {saved, "3", []settingscatalog.Change{automatic, {ID: "synthetic-3", Revision: 3, Key: "global-cap", Old: "2", New: "3", Actor: Actor}}, model.ErrConflict, false},
		"proposed in the chat":  {saved, "2", []settingscatalog.Change{with(automatic, func(c *settingscatalog.Change) { c.Actor = "Marshal" })}, model.ErrInvalid, true},
		"another value in use":  {saved, "5", []settingscatalog.Change{automatic}, model.ErrConflict, false},
		"pinned since":          {intent(store.SettingIntentKept), "2", []settingscatalog.Change{automatic}, model.ErrConflict, true},
		"saved again since":     {intent(store.SettingIntentSet), "2", []settingscatalog.Change{automatic}, model.ErrConflict, true},
		"unreadable":            {intent(store.SettingIntentUnreadable), "2", []settingscatalog.Change{automatic}, model.ErrConflict, true},
	} {
		t.Run(name, func(t *testing.T) {
			got, err := Undoable(automatic.ID, c.intent, c.value, c.changes)
			if !errors.Is(err, c.want) || c.want == nil && got != automatic {
				t.Errorf("%+v, %v; want %v", got, err, c.want)
			}
			if pinned := Pinned(c.intent, c.changes); pinned != c.pinned {
				t.Errorf("pinned: %v", pinned)
			}
		})
	}
}

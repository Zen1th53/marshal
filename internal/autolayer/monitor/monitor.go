// Package monitor holds the rules for taking back a setting that Marshal
// changed by itself. It reads nothing and changes nothing.
package monitor

import (
	"fmt"

	"github.com/Zen1th53/marshal/internal/model"
	"github.com/Zen1th53/marshal/internal/settingscatalog"
	"github.com/Zen1th53/marshal/internal/store"
)

// Actor is the name in the settings history for a value that Marshal chose by
// itself. It is not the name of the Marshal's own proposals from the chat.
// Nothing saves a setting under this name yet.
const Actor = "automatic"

// Latest returns the newest change of a setting. Changes may come in any order.
func Latest(changes []settingscatalog.Change, key string) (settingscatalog.Change, bool) {
	key = settingscatalog.Canonical(key)
	var latest settingscatalog.Change
	found := false
	for _, c := range changes {
		if settingscatalog.Canonical(c.Key) == key && (!found || c.Revision > latest.Revision) {
			latest, found = c, true
		}
	}
	return latest, found
}

// Pinned reports whether the value in use is the owner's, so that Marshal
// leaves it alone. A value that Marshal saved by itself looks like a saved value
// of the project, but it is nobody's pin.
func Pinned(intent store.SettingIntent, changes []settingscatalog.Change) bool {
	if intent.Holder != store.SettingHeldByOwner {
		return false
	}
	latest, ok := Latest(changes, intent.Key)
	return intent.Reason != store.SettingIntentSaved || !ok || latest.Actor != Actor
}

// Undoable returns the automatic change with this ID when it may still be taken
// back. Whatever was decided after it wins: a newer change, a pin, or another
// value in use.
func Undoable(id string, intent store.SettingIntent, value string, changes []settingscatalog.Change) (settingscatalog.Change, error) {
	latest, ok := Latest(changes, intent.Key)
	switch {
	case !ok || latest.ID != id:
		return latest, fmt.Errorf("%w: %s changed again since then, so nothing was undone", model.ErrConflict, intent.Key)
	case latest.Actor != Actor:
		return latest, fmt.Errorf("%w: Marshal did not make this change of %s by itself", model.ErrInvalid, intent.Key)
	case latest.New != value:
		return latest, fmt.Errorf("%w: %s has another value now, so nothing was undone", model.ErrConflict, intent.Key)
	case intent.Reason == store.SettingIntentUnreadable:
		return latest, fmt.Errorf("%w: the settings history cannot be read, so %s stays as it is", model.ErrConflict, intent.Key)
	case Pinned(intent, changes):
		return latest, fmt.Errorf("%w: you pinned %s after this change, so it stays as it is", model.ErrConflict, intent.Key)
	}
	return latest, nil
}

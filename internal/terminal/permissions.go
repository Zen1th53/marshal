package terminal

import (
	"cmp"
	"slices"

	"github.com/Zen1th53/marshal/internal/terminal/screen"
)

// The permission modes are the engine's own: the window shows them in the
// engine's words and passes the chosen one on. Unlike the engine and the model,
// the choice counts for one conversation only.

// allowed is the permission mode of the conversation on the screen.
type allowed struct {
	engine, id string // the ID means something only for this engine; "" when nobody chose or it is not known
	unsent     bool   // chosen here for the next message, so nothing older may replace it
}

// permissionID is the chosen mode, "" when none was chosen for the present engine.
func (w *window) permissionID() string {
	if w.allowed.engine != w.present().EngineID {
		return ""
	}
	return w.allowed.id
}

// permission is the mode to show: the chosen one, else the one the engine begins
// in. It is empty when the engine does not list it.
func (w *window) permission() Permission {
	e := w.engine(w.present().EngineID)
	id := cmp.Or(w.permissionID(), e.UsualPermission)
	if i := slices.IndexFunc(e.Permissions, func(p Permission) bool { return p.ID == id }); i >= 0 && id != "" {
		return e.Permissions[i]
	}
	return Permission{}
}

func (w *window) choosePermission(i int) {
	e := w.engine(w.present().EngineID)
	if w.busy || i >= len(e.Permissions) {
		return
	}
	w.allowed = allowed{engine: e.ID, id: e.Permissions[i].ID, unsent: true}
}

// permissionChanged takes over the mode the engine went into by itself, so that
// the next message does not take it back.
func (w *window) permissionChanged(id string) {
	if id != "" && !w.allowed.unsent {
		w.allowed = allowed{engine: cmp.Or(w.allowed.engine, w.present().EngineID), id: id}
	}
}

// permissionFrom takes over the mode a conversation was last held in.
func (w *window) permissionFrom(past []Past) {
	if engine := w.allowed.engine; w.allowed.unsent && (engine == "" || engine == w.present().EngineID) {
		return
	}
	for i := len(past) - 1; i >= 0; i-- {
		if c := past[i].Choice; past[i].FromUser && c.EngineID != "" {
			w.allowed = allowed{engine: c.EngineID, id: c.Permission}
			return
		}
	}
}

// permissionRows are the modes of an engine for the page, each with the engine's
// own words under it. A click on the words chooses too.
func (w *window) permissionRows(e Engine) []screen.Row {
	if len(e.Permissions) == 0 {
		return nil
	}
	rows := []screen.Row{{Words: true}, {Button: screen.Button{Label: "Permissions"}, Head: true}}
	present, width := w.permission(), screen.PageText(w.cols, false)
	for i, p := range e.Permissions {
		id := numbered(choosePermission, i)
		rows = append(rows, screen.Row{Button: screen.Button{ID: id, Label: p.Name}, Mark: p.ID == present.ID})
		for _, r := range words(p.About, screen.Quiet, 2, width) {
			r.ID = id
			rows = append(rows, r.Row)
		}
	}
	for _, r := range words("It counts for this conversation only.", screen.Quiet, 0, width) {
		rows = append(rows, r.Row)
	}
	return rows
}

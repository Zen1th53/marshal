package terminal

import (
	"cmp"

	"github.com/Zen1th53/marshal/internal/terminal/screen"
)

// The permission modes are the engine's own: the window shows them in the
// engine's words and passes the chosen one on. Unlike the engine and the model,
// the choice counts for one conversation only.

// allowed is the permission mode of the conversation on the screen.
type allowed struct {
	engine, id string // the ID means something only for this engine; "" when nobody chose or it is not known
	unsent     bool   // chosen here for the next message, so nothing older may replace it
	// begins is the mode that was shown when the conversation began without a choice.
	// It is only shown: what a new one begins in may have changed since.
	begins string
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
	id := w.permissionID()
	if id == "" && w.main.conversation != "" && w.allowed.engine == e.ID {
		id = w.allowed.begins
	}
	return e.permission(cmp.Or(id, e.UsualPermission))
}

// beginsIn remembers the mode of a conversation that was begun while the list of
// engines was on its way.
func (w *window) beginsIn() {
	a := &w.allowed
	if w.listing == 0 && len(w.main.entries) > 0 && a.engine != "" && a.engine == w.present().EngineID && a.id == "" && a.begins == "" {
		a.begins = w.engine(a.engine).UsualPermission
	}
}

// permission is the mode of that ID, empty when the engine does not list it.
func (e Engine) permission(id string) Permission {
	for _, p := range e.Permissions {
		if p.ID == id && id != "" {
			return p
		}
	}
	return Permission{}
}

// atWork is what the last line says of the talk on the screen: its engine, and the
// permission mode that is in. A worker has its own, whatever the conversation has. shorter
// are ways to say the engine that keep the name of the model whole, the longest first.
func (w *window) atWork() (name string, shorter []string, mode Permission) {
	j := w.at.job
	if j == nil {
		n := w.nameParts(w.present())
		return w.engineName(), shorterNames(n.Engine, n.Model), w.permission()
	}
	e, name := w.engine(j.with.EngineID), w.nameOf(j.with)
	n := w.nameParts(j.with)
	shorter = shorterNames(n.Engine, n.Model)
	if j.ran.ID != "" {
		with := w.runWith(j.ran)
		if said := inWords(with...); said != "" {
			name, shorter = said, shorterNames(with[0], with[1])
		}
		for _, one := range w.engines {
			if one.Name == with[0] && j.with.EngineID != "" { // a run may call its engine by the name
				e = one
			}
		}
	}
	return name, shorter, e.permission(cmp.Or(j.permission, e.WorkPermission))
}

func shorterNames(engine, model string) []string {
	if model == "" {
		return nil
	}
	return []string{inWords(engine, model), model}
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
	if w.allowed.unsent && w.allowed.engine == w.present().EngineID {
		return
	}
	for i := len(past) - 1; i >= 0; i-- {
		if c := past[i].Choice; past[i].FromUser && c.EngineID != "" {
			w.allowed = allowed{engine: c.EngineID, id: c.Permission}
			return
		}
	}
}

func (w *window) openPermissions() {
	w.page, w.boxed, w.moved = &page{kind: permissionsPage}, false, w.now()
	w.page.show = w.page.marked(w)
	w.loadEngines()
}

// permissionRows are the modes of an engine for the page, each with the engine's
// own words under it. A click on the words chooses too.
func (w *window) permissionRows(e Engine) []screen.Row {
	if len(e.Permissions) == 0 {
		return nil
	}
	rows := []screen.Row{{Button: screen.Button{Label: e.Name}, Head: true}}
	present, width := w.permission(), screen.PageText(w.cols, false, w.placed())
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

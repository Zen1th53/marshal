package terminal

import (
	"cmp"
	"slices"
	"strings"

	"github.com/Zen1th53/marshal/internal/terminal/screen"
)

// pick is the engine, model, effort and permission mode for one piece of work. It begins
// with what is usual for such work, else with those of the conversation, and changing it
// changes nothing else. The mode is never that of the conversation: it begins with the one
// of the settings, or with that of the run which the work goes on from.
type pick struct {
	choice  Choice // its Permission only when the user chose one here
	open    bool   // the list of the engines
	modes   bool   // the list of the permission modes
	touched bool
	asking  bool // Usual has not answered yet
	from    Run  // the run that the page is about, if any
}

func (w *window) pickFor(what string) *pick {
	p := &pick{choice: Choice{EngineID: w.present().EngineID, ModelID: w.choice.ModelID, Effort: w.choice.Effort}}
	if w.needs.Work.Usual != nil {
		p.asking = true
		w.later(func() func() {
			c := w.needs.Work.Usual(what)
			return func() {
				p.asking = false
				if !p.touched && c.EngineID != "" {
					p.choice = Choice{EngineID: c.EngineID, ModelID: c.ModelID, Effort: c.Effort}
				}
			}
		})
	}
	return p
}

// now is the choice that is sent. The engines may have come only after the page.
func (p *pick) now(w *window) Choice {
	if p.choice.EngineID == "" {
		p.choice.EngineID = w.present().EngineID
	}
	c := w.whole(p.choice)
	// Keep an explicit mode even while the engine list is unavailable.
	c.Permission = cmp.Or(p.choice.Permission, p.mode(w).ID)
	return c
}

// mode is the permission mode that is named and sent, empty when it is not known.
func (p *pick) mode(w *window) Permission {
	e := w.engine(cmp.Or(p.choice.EngineID, w.present().EngineID))
	if chosen := e.permission(p.choice.Permission); chosen.ID != "" {
		return chosen
	}
	if name, _ := w.named(p.from.Engine, ""); name != "" && name == e.Name {
		if before := e.permission(p.from.Mode.ID); before.ID != "" {
			return before
		}
	}
	return e.permission(e.WorkPermission)
}

// whole names what is usual where nothing was chosen, so that a piece of work is done by
// what the window says about it. An effort that the model is known not to have gives way to
// its usual one.
func (w *window) whole(c Choice) Choice {
	e := w.engine(c.EngineID)
	c.ModelID = cmp.Or(c.ModelID, e.Usual)
	m := e.model(c.ModelID)
	known := len(m.Levels) > 0 || m.ID != "" && !e.Coming
	if c.Effort == "" || known && m.effort(c.Effort).ID == "" {
		c.Effort = m.UsualEffort
	}
	return c
}

// hold keeps with the conversation what the window shows when its message goes out and nobody
// has chosen anything: what is usual can change later, and the conversation does not. A new
// conversation begins with what is usual then.
func (w *window) hold() {
	c := w.present()
	if w.picks > 0 || c.EngineID == "" {
		return
	}
	if w.before == nil {
		w.before = &picked{w.choice, w.picks}
	}
	if w.choice.Effort == "" {
		w.held = c
	}
	w.choice, w.picks = c, 1
}

// chosenEffort is the effort that goes along to another model: only one that was chosen, not
// one that was merely usual with the model before.
func (w *window) chosenEffort() string {
	c := w.choice
	if c.Permission = ""; c == w.held {
		return ""
	}
	return c.Effort
}

// nameOf is a choice in words, with what is usual for what nobody chose.
func (w *window) nameOf(c Choice) string {
	e := w.engine(c.EngineID)
	c = w.whole(c)
	m := e.model(c.ModelID)
	return inWords(e.Name, m.name(), m.effort(c.Effort).Name)
}

// inWords puts what is known of an engine, a model and an effort behind one another.
func inWords(names ...string) string {
	return strings.Join(slices.DeleteFunc(names, func(s string) bool { return s == "" }), " ")
}

// rows are the present choice, and under it the list while it is open.
func (p *pick) rows(w *window) []row {
	c := p.now(w)
	name := w.nameOf(c)
	if name == "" {
		return nil // no engine is known
	}
	rows := []row{item("Engine for this", name, func() { p.open = !p.open; w.moved = w.now() })}
	if p.open {
		rows = append(rows, p.engineRows(w, c)...)
	}
	return append(rows, p.modeRows(w, c)...)
}

// modeRows are the permission mode, and under it the engine's own modes while they are open.
func (p *pick) modeRows(w *window, c Choice) []row {
	e := w.engine(c.EngineID)
	if len(e.Permissions) == 0 {
		return nil
	}
	rows := []row{item("Permissions for this", cmp.Or(e.permission(c.Permission).Name, "not known"), func() { p.modes = !p.modes; w.moved = w.now() })}
	if !p.modes {
		return rows
	}
	for _, one := range e.Permissions {
		choose := func() {
			p.choice, p.touched, p.modes, w.moved = c, true, false, w.now()
			p.choice.Permission = one.ID
		}
		r := item(one.Name, "", choose)
		r.Indent, r.Mark = 4, one.ID == c.Permission
		rows = append(rows, r)
		for _, about := range words(one.About, screen.Quiet, 6, screen.PageText(w.cols, true, w.placed())) {
			about.do = choose
			rows = append(rows, about)
		}
	}
	return append(rows, gap())
}

func (p *pick) engineRows(w *window, c Choice) []row {
	var rows []row
	e := w.engine(c.EngineID)
	present := c.ModelID
	if present == "" {
		present = e.Usual
	}
	add := func(label string, mark bool, to Choice) {
		r := item(label, "", func() { p.choice, p.touched = to, true })
		r.Indent, r.Mark = 4, mark
		rows = append(rows, r)
	}
	for _, one := range w.engines {
		head := title(one.Name)
		head.Indent = 2
		rows = append(rows, head)
		for _, m := range one.Models {
			to := Choice{EngineID: one.ID, ModelID: m.ID}
			if one.ID == c.EngineID { // the modes of another engine are not these
				to.Permission = p.choice.Permission
			}
			if m.effort(c.Effort).ID != "" {
				to.Effort = c.Effort
			}
			add(m.name(), one.ID == c.EngineID && m.ID == present, to)
		}
	}
	if m := e.model(present); len(m.Levels) > 0 {
		head := title("Effort")
		head.Indent = 2
		rows = append(rows, head)
		now := c.Effort
		if now == "" {
			now = m.UsualEffort
		}
		for _, one := range m.Levels {
			add(one.Name, one.ID == now, Choice{EngineID: c.EngineID, ModelID: present, Effort: one.ID, Permission: p.choice.Permission})
		}
	}
	return append(rows, gap())
}

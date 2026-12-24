package terminal

import (
	"slices"
	"strings"
)

// pick is the engine, model and effort for one piece of work. It begins with what
// is usual for such work, else with those of the conversation, and changing it
// changes nothing else.
type pick struct {
	choice  Choice
	open    bool
	touched bool
}

func (w *window) pickFor(what string) *pick {
	p := &pick{choice: Choice{EngineID: w.present().EngineID, ModelID: w.choice.ModelID, Effort: w.choice.Effort}}
	if w.needs.Work.Usual != nil {
		w.later(func() func() {
			c := w.needs.Work.Usual(what)
			return func() {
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
	return p.choice
}

// nameOf is a choice in words, with what is usual for what nobody chose.
func (w *window) nameOf(c Choice) string {
	e := w.engine(c.EngineID)
	id := c.ModelID
	if id == "" {
		id = e.Usual
	}
	m := e.model(id)
	effort := c.Effort
	if effort == "" {
		effort = m.UsualEffort
	}
	return inWords(e.Name, m.Name, m.effort(effort).Name)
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
	if !p.open {
		return rows
	}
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
			if m.effort(c.Effort).ID != "" {
				to.Effort = c.Effort
			}
			add(m.Name, one.ID == c.EngineID && m.ID == present, to)
		}
	}
	if m := e.model(present); len(m.efforts()) > 0 {
		head := title("Effort")
		head.Indent = 2
		rows = append(rows, head)
		now := c.Effort
		if now == "" {
			now = m.UsualEffort
		}
		for _, one := range m.efforts() {
			add(one.Name, one.ID == now, Choice{EngineID: c.EngineID, ModelID: present, Effort: one.ID})
		}
	}
	return append(rows, gap())
}

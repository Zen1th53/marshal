package terminal

import (
	"strings"

	"github.com/Zen1th53/marshal/internal/terminal/screen"
)

// A design that was written while the user looked at something else comes to the
// conversation as a card, so that nobody has to look for it.

type design struct {
	order, text string
	whole       bool
}

// showDesign reads the design that has just been written for an order.
func (w *window) showDesign(order string) {
	if w.needs.Work.Goal == nil {
		return
	}
	w.later(func() func() {
		g, err := w.needs.Work.Goal()
		return func() {
			if text := strings.TrimSpace(g.Design); err == nil && text != "" {
				w.designed, w.moved = &design{order: oneLine(order), text: text}, w.now()
			}
		}
	})
}

func (w *window) designNote(d *design) *note {
	n := &note{entry: screen.Entry{Kind: screen.Question, Title: "The design is written", Text: shortened(d.order), Plan: d.text, Whole: d.whole}}
	n.button("All right", func() { w.designed = nil })
	n.button("What the tasks are for", func() { w.designed = nil; w.openGoal() })
	n.entry.All.ID = numbered(pressCard, len(n.do))
	n.do = append(n.do, func() { d.whole = true })
	return n
}

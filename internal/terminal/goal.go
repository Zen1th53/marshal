package terminal

import (
	"context"
	"strings"

	"github.com/Zen1th53/marshal/internal/terminal/editor"
	"github.com/Zen1th53/marshal/internal/terminal/screen"
)

// What the tasks are for: the orders, what always holds, the design, and what an engine
// found in the plan before anything was built.

// linesOfOrder is how much of one order the page shows.
const linesOfOrder = 3

func (w *window) openGoal() {
	n := w.needs.Work
	var g Goal
	read, sure := false, false
	with := w.pickFor("review")
	var p *page
	load := func(change func() error) {
		if p.waiting {
			return
		}
		w.load(p, "", func() (func(), error) {
			if change != nil {
				if err := change(); err != nil {
					return nil, err
				}
			}
			got, err := n.Goal()
			return func() {
				if err == nil {
					g, read, sure = got, true, false
				}
			}, err
		})
	}
	p = w.openSheet(&sheet{title: "What the tasks are for", wide: true, back: w.openFunctions, rows: func(width int) []row {
		if !read {
			return nil
		}
		if sure {
			return append(words("The orders, the design and the review of the plan go. The requirements and the tasks stay.", screen.Normal, 0, width),
				push("Keep them", func() { sure = false; w.moved = w.now() }), push("Yes, forget them", func() { load(n.ForgetGoal) }))
		}
		rows := []row{title("What always holds")}
		rows = append(rows, words(or(g.Requirements, "Nothing is written down yet. Every engine that plans or builds is told it."), toneOf(g.Requirements), 2, width)...)
		if n.SaveNotes != nil {
			rows = append(rows, push("Write what always holds", func() { w.writeNote("What always holds", func(g *Goal) *string { return &g.Requirements }) }))
		}
		rows = append(rows, gap(), title("The design"))
		rows = append(rows, words(or(g.Design, "There is none yet."), toneOf(g.Design), 2, width)...)
		if n.Design != nil {
			rows = append(rows, push("Let an engine write the design", func() { w.openDesign(g) }))
		}
		if n.SaveNotes != nil {
			rows = append(rows, push("Write the design yourself", func() { w.writeNote("The design", func(g *Goal) *string { return &g.Design }) }))
		}
		rows = append(rows, gap(), title("Before anything is built"))
		if v := g.Review; v != nil {
			rows = append(rows, w.reviewRows(v, width)...)
		} else {
			rows = append(rows, words("Nobody has looked at the plan yet.", screen.Quiet, 2, width)...)
		}
		if n.ReviewPlan != nil {
			rows = append(append(rows, with.rows(w)...), push("Let fresh eyes look at the plan", func() {
				w.startJob(job{what: "goal", title: "Review: the plan"}, "Review: the plan", nil, with.now(w),
					func(ctx context.Context, c Choice) <-chan Event { return n.ReviewPlan(ctx, c) })
			}))
		}
		if len(g.Orders) > 0 {
			rows = append(rows, gap(), title("What was ordered"))
			for _, o := range g.Orders {
				said := words(strings.TrimSpace(o), screen.Normal, 2, width)
				if len(said) > linesOfOrder {
					said = append(said[:linesOfOrder:linesOfOrder], words("…", screen.Quiet, 2, width)...)
				}
				rows = append(rows, said...)
			}
		}
		if n.ForgetGoal != nil && (len(g.Orders) > 0 || g.Design != "" || g.Review != nil) {
			rows = append(rows, gap(), push("Forget the orders and the design", func() { sure = true; w.moved = w.now() }))
		}
		return rows
	}})
	load(nil)
	p.sheet.again = func() func() (func(), error) {
		return func() (func(), error) {
			got, err := n.Goal()
			return func() { g, read = got, true }, err
		}
	}
}

func or(text, none string) string {
	if strings.TrimSpace(text) == "" {
		return none
	}
	return text
}

func toneOf(text string) screen.Tone {
	if strings.TrimSpace(text) == "" {
		return screen.Quiet
	}
	return screen.Normal
}

// writeNote lets the user write one of the two texts. Both are saved together, so the
// other one is read again right before: an engine may have written it in the meantime.
func (w *window) writeNote(name string, of func(*Goal) *string) {
	n := w.needs.Work
	text := &editor.Text{}
	read := false
	var p *page
	save := func() {
		if !read || p.waiting {
			return
		}
		written := strings.TrimSpace(text.String())
		w.load(p, "", func() (func(), error) {
			g, err := n.Goal()
			if err == nil {
				*of(&g) = written
				err = n.SaveNotes(g.Requirements, g.Design)
			}
			return func() {
				if err == nil {
					w.notice = "It is saved."
					if w.page == p {
						w.openGoal()
					}
				}
			}, err
		})
	}
	p = w.openSheet(&sheet{title: name, wide: true, back: w.openGoal, field: text, label: name,
		enter: func() { text.Insert("\n") },
		rows:  func(int) []row { return []row{push("Save it", save)} }})
	w.load(p, "", func() (func(), error) {
		g, err := n.Goal()
		return func() {
			if err == nil && !read {
				if text.String() == "" { // else something was written already
					text.Set(*of(&g))
				}
				read = true
			}
		}, err
	})
}

// openDesign asks what is to be designed; the last order stands there already.
func (w *window) openDesign(g Goal) {
	n := w.needs.Work
	text, with := &editor.Text{}, w.pickFor("design")
	if len(g.Orders) > 0 {
		text.Set(g.Orders[len(g.Orders)-1])
	}
	start := func() {
		order := strings.TrimSpace(text.String())
		if order == "" {
			w.notice = "Write first what is to be designed."
			return
		}
		w.startJob(job{what: "design", title: "Design"}, order, nil, with.now(w),
			func(ctx context.Context, c Choice) <-chan Event { return n.Design(ctx, order, nil, c) })
	}
	w.openSheet(&sheet{title: "Design", wide: true, back: w.openGoal, field: text, label: "What is to be designed?", enter: start,
		rows: func(width int) []row {
			rows := with.rows(w)
			if strings.TrimSpace(g.Design) != "" {
				rows = append(rows, words("It takes the place of the design that is there.", screen.Quiet, 0, width)...)
			}
			return append(rows, push("Write the design", start))
		}})
}

// reviewRows are what a reviewer found.
func (w *window) reviewRows(v *Review, width int) []row {
	engine, model := w.named(v.Engine, v.Model)
	facts := strings.Trim(inWords(engine, model)+between+w.clock(v.At), between)
	rows := words(facts, screen.Quiet, 0, width)
	if len(v.Findings) == 0 {
		rows = append(rows, words("Nothing is wrong.", screen.Fine, 0, width)...)
	}
	for _, f := range v.Findings {
		rows = append(rows, words(strings.TrimLeft(f.Serious+"  "+f.Place, " "), screen.Quiet, 0, width)...)
		rows = append(rows, words(f.Wrong, screen.Normal, 2, width)...)
	}
	return rows
}

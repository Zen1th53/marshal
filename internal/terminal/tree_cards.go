package terminal

import (
	"strings"

	"github.com/Zen1th53/marshal/internal/terminal/screen"
)

// Tree buttons belong to the painted frame. Their positions never stand for
// project identifiers, including when two parts have the same display name.
func (w *window) treeCards() []screen.Entry {
	v := w.tree
	if v == nil {
		return nil
	}
	v.buttons = nil
	var cards []screen.Entry
	add := func(n *note) {
		for i, do := range n.do {
			n.entry.Choices[i].ID = numbered(treeButton, len(v.buttons))
			v.buttons = append(v.buttons, do)
		}
		cards = append(cards, n.entry)
	}
	for _, r := range v.work {
		if !v.dismissed[r.ID] || len(r.Connections) > 0 {
			add(w.workTreeCard(r))
		}
	}
	if !v.hidden && !(w.page != nil && w.page.sheet != nil && w.page.sheet.title == "Architecture") {
		if n := w.projectCard(); n != nil {
			add(n)
		}
	}
	return cards
}

func treeNote(title, text string) *note {
	return &note{entry: screen.Entry{Kind: screen.Question, Title: title, Text: text}}
}

func (w *window) projectCard() *note {
	v, t := w.tree, w.needs.Tree
	n := treeNote("Architecture", v.progress)
	button := func(label string, do func()) {
		if !v.busy && label != "" {
			n.button(label, do)
		}
	}
	line := func(text string) {
		if text != "" {
			n.entry.Text = strings.TrimSpace(n.entry.Text + "\n" + text)
		}
	}
	closeCard := func() { v.hidden = true }
	switch {
	case v.cancel != nil:
		if q := v.question; q != nil {
			line(q.Text)
			if !v.answering {
				for _, c := range q.Choices {
					n.button(c.Label, func() { w.studyAnswer(q, c.ID) })
				}
			}
		}
		n.button("Stop", v.cancel)
	case v.planning:
	case v.growing:
		n.entry.Title = "Grow a branch"
		n.entry.Text = v.feature
		no := "Not now"
		if s := v.suggestion; s != nil {
			line(s.Question)
			for _, c := range s.Choices {
				button(c.Label, func() { w.suggestBranch(c.ID) })
			}
			if len(s.Choices) == 0 {
				no = s.No
				button(s.Yes, func() {
					feature := v.feature
					w.treeCall(func() error { return t.Grow(w.ctx, s.Address, feature) }, func() {
						v.growing, v.why = false, false
						v.progress = "✓ " + s.Yes
					})
				})
				if s.Why != "" {
					button("Why this way?", func() { v.why = !v.why })
					if v.why {
						line(s.Why)
					}
				}
			}
		} else if v.failure != "" && v.feature != "" {
			button("Try again", func() { w.suggestBranch(v.part) })
		} else {
			line("What would you like this branch to do?")
		}
		button(no, func() { v.growing, v.why, v.hidden = false, false, true })
	case v.drawing != nil:
		d := v.drawing
		n.entry.Text = d.Text
		for _, p := range d.Parts {
			if run := v.placeRun; !v.busy && run != "" && t.ChoosePlace != nil {
				n.entry.ChoiceLabels = append(n.entry.ChoiceLabels, p.Label)
				button("Choose this place", func() {
					w.treeCall(func() error { return t.ChoosePlace(w.ctx, run, p.ID) }, func() {
						v.drawing = nil
						v.hidden = true
						w.askResults()
						w.openRun(run, w.closePage)
					})
				})
			} else if !v.busy && t.Suggest != nil && t.Grow != nil && v.Plan == nil {
				n.entry.ChoiceLabels = append(n.entry.ChoiceLabels, p.Label)
				button("Grow a branch", func() { w.beginGrowth(p.ID) })
			} else {
				line(p.Label)
			}
		}
		for _, r := range d.Earlier {
			if v.placeRun != "" && t.ChoosePlace != nil {
				break
			}
			button(r.Title, func() { w.treeMap(r.Revision) })
		}
		button("Close", func() {
			v.drawing = nil
			v.hidden = v.Plan == nil && (v.Study == nil || v.Choice != "") && !v.Offer.Show
		})
	case v.Plan != nil:
		p := v.Plan
		line(p.Text)
		if !v.editing {
			if t.Start != nil {
				button(p.Start, func() {
					w.treeCall(func() error { return t.Start(w.ctx) }, func() {
						v.progress, v.Plan = "✓ "+p.Start, nil
					})
				})
			}
			button(p.Change, func() { w.treeChat(); w.again(""); v.editing = true })
		} else {
			line("✓ " + p.Change)
		}
	case v.Study != nil:
		s := v.Study
		line(s.Summary)
		if v.Choice != "" {
			line("✓ " + v.Choice)
		}
		if v.Choice == "" || v.reconsider {
			for _, c := range []string{s.Choice, s.Leave} {
				button(c, func() { w.chooseTree(c) })
			}
		}
		button(s.Ask, func() { v.why = !v.why })
		if v.why {
			line(s.Why)
		}
		button("Show tree breaks", func() { v.breaks = !v.breaks })
		if v.breaks {
			line(strings.Join(s.Findings, "\n"))
			n.entry.QuietLines = s.Limits
		}
		if v.Choice != "" {
			button("Close", closeCard)
		}
	case v.Offer.Study != "" && (v.Offer.Show || v.failure != "" || v.progress != ""):
		line(v.Offer.Text)
		button(v.Offer.Study, w.studyProject)
		if t.DeferStudy != nil {
			button(v.Offer.Later, func() {
				w.treeCall(func() error { return t.DeferStudy(w.ctx) }, func() { v.Offer.Show = false; closeCard() })
			})
		}
	default:
		if v.progress == "" && v.failure == "" {
			return nil
		}
		button("Close", closeCard)
	}
	line(v.failure)
	if v.failure == stalePlace && t.Map != nil {
		button("Open the map", func() { w.treeMap(0) })
	}
	return n
}

func (w *window) workTreeCard(r Run) *note {
	v := w.tree
	n := treeNote(r.name(), r.Why)
	if c := r.TreeCheck; c != nil {
		n.entry.Text = c.Lines(v.details[r.ID])
		n.entry.QuietLines = c.Limits
		if (c.Refused || len(c.Findings) > 0) && !v.details[r.ID] {
			n.button("Show all", func() { v.details[r.ID] = true })
		}
	}
	if r.Why == uncommittedPlace || r.Why == stalePlace {
		n.entry.Text = r.Why
	}
	if r.Why == stalePlace && w.needs.Tree.Map != nil {
		n.button("Open the map", func() { w.placeMap(0, r.ID) })
	}
	if len(r.Connections) > 0 && w.needs.Tree.Join != nil {
		j := r.Connections[0]
		n.entry.Text = strings.TrimSpace(n.entry.Text + "\n" + j.Text)
		if failure := v.joinFailure[r.ID]; failure != "" {
			n.entry.Text += "\n" + failure
		}
		if id, pending := v.joining[r.ID]; pending && id == j.ID {
			return n
		}
		for _, label := range []string{"Connect the branch", "Keep separate"} {
			n.button(label, func() {
				v.joiningNow++
				v.joining[r.ID] = j.ID
				delete(v.joinFailure, r.ID)
				w.later(func() func() {
					err := w.needs.Tree.Join(w.ctx, r.ID, j.ID, label == "Connect the branch")
					return func() {
						v.joiningNow--
						if w.tree != v {
							return
						}
						if err != nil {
							delete(v.joining, r.ID)
							v.joinFailure[r.ID] = sentence(err)
						} else {
							w.askResults()
						}
						w.moved = w.now()
					}
				})
			})
		}
	} else {
		n.button("Close", func() { v.dismissed[r.ID] = true })
	}
	return n
}

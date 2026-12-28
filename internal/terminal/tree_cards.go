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
		if closed, ok := v.dismissed[r.ID]; !ok || closed != r.joinChoice() {
			add(w.workTreeCard(r))
		}
	}
	if !v.hidden && !(w.page != nil && w.page.sheet != nil && w.page.sheet.title == "Architecture") {
		if n := w.projectCard(); n != nil {
			add(n)
		}
	}
	if v.CanPlan && v.Plan == nil && !v.busy && !v.planning && !v.growing && v.drawing == nil && w.main.turn == nil && w.ready() {
		n := &note{entry: screen.Entry{Kind: screen.Facts}}
		n.button("Plan this as a tree", func() { w.sendDraft(true) })
		add(n)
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
		if v.Plan != nil {
			line(v.Plan.Text)
		}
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
			if run, decision := v.placeRun, v.placeDecision; !v.busy && run != "" && t.ChoosePlace != nil {
				n.entry.ChoiceLabels = append(n.entry.ChoiceLabels, p.Label)
				button("Choose this place", func() {
					w.treeCall(func() error { return t.ChoosePlace(w.ctx, run, decision, p.ID) }, func() {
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
					w.treeCall(func() error { return t.Start(w.ctx, p.Version) }, func() {
						v.progress, v.Plan, v.CanPlan = "✓ "+p.Start, nil, false
					})
				})
			}
			button(p.Change, func() { w.treeChat(); w.again(""); v.editing = true })
		} else {
			line("What should change? Use the message box below to revise the plan.")
		}
	case v.Study != nil:
		s := v.Study
		line(s.Summary)
		if t.Study != nil && v.progress == studyStopped {
			button("Study again", w.studyProject)
		}
		if v.Choice != "" {
			line("✓ " + v.Choice)
		}
		if v.Choice == "" || v.reconsider {
			for _, c := range []string{s.Choice, s.Leave} {
				button(c, func() { w.chooseTree(s.Version, c) })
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

// whyMost is how many rows of a reason a card shows at first. An engine can write a long one, and
// its beginning has to stay on the screen with the buttons.
const whyMost = 8

func (w *window) workTreeCard(r Run) *note {
	v := w.tree
	if r.State == RunRunning && r.breaksTree() {
		n := &note{entry: screen.Entry{Kind: screen.Facts, Text: "Sent back to be fixed: " + oneLine(r.TreeCheck.First)}}
		if stop := w.needs.Work.StopJob; stop != nil {
			n.button("Stop", func() {
				w.later(func() func() {
					stop(r.ID)
					return w.askResults
				})
			})
		}
		return n
	}
	why, folded := r.whyNow(), false
	if rows := screen.Wrap(why, max(min(w.cols-8, 96), 1)); !v.details[r.ID] && len(rows) > whyMost+1 {
		why, folded = strings.Join(rows[:whyMost], "\n")+"\n…", true
	}
	n := treeNote(r.name(), why)
	if c := r.TreeCheck; c != nil {
		found := c.Lines(v.details[r.ID])
		n.entry.Text = strings.TrimSpace(why + "\n\n" + found) // apart, or it reads like one more old break
		n.entry.QuietLines = c.Limits
		folded = folded || !v.details[r.ID] && found != c.Lines(true)
	}
	if folded {
		n.button("Show all", func() { v.details[r.ID] = true })
	}
	if (r.Why == uncommittedPlace || r.Why == stalePlace) && !r.breaksTree() {
		n.button("Show the work", func() { w.openRun(r.ID, w.closePage) })
	}
	if r.Why == uncommittedPlace && r.Button != nil && w.needs.Press != nil {
		n.button(r.Button.Title, func() { w.press(*r.Button) })
	}
	if (r.Why == stalePlace || r.Why == uncommittedPlace) && w.needs.Tree.Map != nil {
		n.button("Open the map", func() { w.placeMap(0, r.ID, r.Decision) })
	}
	choice := r.joinChoice()
	if r.breaksTree() {
		if r.decidableBreak() {
			if len(r.InTheWay) > 0 {
				n.entry.Text += "\nYour uncommitted changes block the merge. Open the work to commit them or put them aside.\n" + strings.Join(r.InTheWay, "\n")
			}
			if len(r.Dropped) > 0 {
				for _, row := range droppedRows(r.Dropped, w.cols) {
					n.entry.Text += "\n" + row.Label
				}
			}
			w.breakButtons(r, n.button)
		}
		n.button("Show the work", func() { w.openRun(r.ID, w.closePage) })
		n.button("Close", func() { v.dismissed[r.ID] = choice })
		return n
	}
	if r.Joining {
		n.entry.Text = strings.TrimSpace(n.entry.Text + "\nConnecting the branch…")
	} else if len(r.Connections) > 0 {
		n.entry.Text = strings.TrimSpace(n.entry.Text + "\n\n" + r.Connections[0].Text)
	}
	w.joinButtons(r, n.button)
	if !r.needsJoin() {
		n.button("Close", func() { v.dismissed[r.ID] = choice })
	}
	return n
}

func (r Run) breaksTree() bool { return r.TreeCheck != nil && r.TreeCheck.Refused }

// whyNow is Why as it stands beside what was found in the tree. Work that did not finish and
// breaks the tree has the break for its reason, so that is not told twice.
func (r Run) whyNow() string {
	if r.breaksTree() && r.State != RunFinished && r.Why != stalePlace && r.Why != uncommittedPlace {
		return ""
	}
	return r.Why
}

func (r Run) decidableBreak() bool {
	return r.breaksTree() && r.State != RunRunning && r.State != RunAccepted && r.State != RunDeclined &&
		!r.Joining && !r.GoneOn && !r.takenUp && !r.Empty && r.Branch != ""
}

func (w *window) breakButtons(r Run, button func(string, func())) {
	work := w.needs.Work
	chat := r.Conversation
	if chat == "" {
		chat = w.main.conversation
	}
	if work.Accept != nil {
		button("Accept", w.treeAction(r, func() error {
			_, err := work.Accept(w.ctx, r.ID, r.Decision, chat)
			return err
		}))
	}
	w.fixButtons(r, button, w.closePage)
	if work.Decline != nil {
		button("Decline", w.treeAction(r, func() error {
			d, err := work.Decline(w.ctx, r.ID, r.Decision)
			if d.Note != "" {
				w.post(func() { w.notice = d.Note })
			}
			return err
		}))
	}
}

func (r Run) needsJoin() bool {
	return !r.CanUndoJoin && !r.Joining && len(r.Connections) > 0
}

func (w *window) joinButtons(r Run, button func(string, func())) {
	v, choice := w.tree, r.joinChoice()
	if pending, ok := v.joining[r.ID]; ok && pending == choice {
		return
	}
	act := func(label string, call func() error) {
		button(label, w.treeAction(r, call))
	}
	t := w.needs.Tree
	if r.needsJoin() && t.Join != nil {
		for _, label := range []string{"Connect the branch", "Keep separate"} {
			act(label, func() error { return t.Join(w.ctx, r.ID, r.Decision, choice.connection, label == "Connect the branch") })
		}
	} else if r.CanUndoJoin && t.UndoJoin != nil {
		act("Choose again", func() error { return t.UndoJoin(w.ctx, r.ID, r.Decision) })
	}
}

func (w *window) treeAction(r Run, call func() error) func() {
	v, choice := w.tree, r.joinChoice()
	return func() {
		if pending, ok := v.joining[r.ID]; ok && pending == choice {
			return
		}
		v.joiningNow++
		v.joining[r.ID] = choice

		w.later(func() func() {
			err := call()
			return func() {
				v.joiningNow--
				if w.tree != v {
					return
				}
				if v.joining[r.ID] == choice {
					delete(v.joining, r.ID)
				}
				if err != nil {
					w.notice = sentence(err)
				}
				w.askResults()
				w.readAgain()
				w.moved = w.now()
			}
		})
	}
}

// A new choice can refer to the same connection after a decision.
type joinChoice struct {
	decision, connection string
	undo, joining        bool
}

func (r Run) joinChoice() joinChoice {
	c := joinChoice{decision: r.Decision, undo: r.CanUndoJoin, joining: r.Joining}
	if len(r.Connections) > 0 {
		c.connection = r.Connections[0].ID
	}
	return c
}

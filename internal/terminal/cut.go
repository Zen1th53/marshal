package terminal

import (
	"fmt"
	"slices"
	"strings"

	"github.com/Zen1th53/marshal/internal/terminal/screen"
)

// What Marshal did not live to see the end of: the first screen names each reply and each
// piece of work, with the click that leads there. It stands there until the user has decided
// about it, in whichever window, or wants to see it later.

const (
	cutsLooked = 3 // in how many of the last conversations it looks itself, without CutOffs
	cutsNamed  = 4 // how many things the card names; the others are counted
)

// cut is one thing that was cut off.
type cut struct {
	id, name string
	work     bool // it is a run, else a conversation
	lead     bool // whose reply was cut off
	second   bool
}

// CutReply is a conversation whose last message waits for the user's word, because Marshal
// ended before the reply did.
type CutReply struct {
	Conversation string
	Title        string
	// Whose reply was cut off, where two models were asked. Neither or only Lead with one.
	Lead, Second bool
}

func (c cut) line() string {
	switch name := " “" + shortened(c.name) + "”"; {
	case c.work:
		return "The work" + name
	case c.lead && c.second:
		return "Both replies in" + name
	case c.second:
		return "The reply of the second model in" + name
	default:
		return "The reply in" + name
	}
}

// shortened is a name in one line that fits on a button.
func shortened(name string) string {
	all := []rune(oneLine(name))
	if len(all) > 40 {
		all = append(all[:39:39], '…')
	}
	return string(all)
}

// cutIn tells which replies to the last message were cut off and wait for the user's word.
func cutIn(past []Past) (lead, second bool) {
	for _, p := range slices.Backward(past) {
		if p.FromUser {
			break
		}
		if p.CutOff && p.BySecond {
			second = true
		} else if p.CutOff {
			lead = true
		}
	}
	return lead, second
}

// askCuts looks for replies that were cut off. Without SendAgain nobody could decide about
// one, so none is looked for.
func (w *window) askCuts() {
	if w.needs.SendAgain == nil {
		return
	}
	w.cutsAsked++
	ask := w.cutsAsked
	w.later(func() func() {
		if w.needs.CutOffs != nil {
			all, err := w.needs.CutOffs(w.ctx)
			return func() {
				if err != nil || ask != w.cutsAsked {
					return
				}
				w.putCuts(func() {
					w.cutReplies = nil
					for _, c := range all {
						w.cutReplies = append(w.cutReplies, cut{id: c.Conversation, name: c.Title, lead: c.Lead, second: c.Second})
					}
				})
			}
		}
		all, err := w.needs.Conversations(w.ctx, "")
		all = slices.DeleteFunc(slices.Clone(all), func(c Conversation) bool { return c.ReadOnly || c.ID == "" })
		slices.SortStableFunc(all, func(a, b Conversation) int { return b.At.Compare(a.At) }) // a pinned one can stand first
		var found []cut
		for _, c := range all[:min(len(all), cutsLooked)] {
			past, err := w.needs.OpenConversation(w.ctx, c.ID)
			if lead, second := cutIn(past); err == nil && (lead || second) {
				found = append(found, cut{id: c.ID, name: c.Title, lead: lead, second: second})
			}
		}
		return func() {
			if err != nil || ask != w.cutsAsked {
				return
			}
			w.putCuts(func() { w.cutReplies = found })
		}
	})
}

// putCuts changes what was cut off. When the card changes with it, what it moves is not
// clicked by accident.
func (w *window) putCuts(change func()) {
	before := w.cuts()
	if change(); !slices.Equal(before, w.cuts()) {
		w.moved = w.now()
	}
}

// waitsCut reports whether a run was cut off and nobody has gone on with it or decided
// about it.
func (r Run) waitsCut() bool {
	return r.CutOff && r.State == RunStopped && !r.GoneOn && !r.takenUp && !r.triedAgain
}

func cutRuns(all []Run) []cut {
	var found []cut
	for _, r := range all {
		if r.waitsCut() {
			found = append(found, cut{id: r.ID, name: r.name(), work: true})
		}
	}
	return found
}

// cuts is what the card names: none that the user wants to see later.
func (w *window) cuts() []cut {
	return slices.DeleteFunc(slices.Concat(w.cutReplies, w.cutWork), func(c cut) bool { return w.cutLater[c.id] })
}

func (w *window) cutNote(all []cut) *note {
	n := &note{entry: screen.Entry{Kind: screen.Question, Title: "Not finished"}}
	lines := []string{"Marshal was closed before this was done:"}
	more := max(len(all)-cutsNamed, 0)
	for _, c := range all[:len(all)-more] {
		lines = append(lines, c.line())
		if c.work {
			n.button("Show the work “"+shortened(c.name)+"”", func() { w.openRun(c.id, w.closePage) })
		} else {
			n.button("Open “"+shortened(c.name)+"”", func() { w.open(c.id) })
		}
	}
	if more > 0 {
		lines = append(lines, fmt.Sprintf("and %d more", more))
	}
	n.entry.Text = strings.Join(lines, "\n")
	n.button("Later", func() {
		if w.cutLater == nil {
			w.cutLater = map[string]bool{}
		}
		for _, c := range all {
			w.cutLater[c.id] = true
		}
	})
	return n
}

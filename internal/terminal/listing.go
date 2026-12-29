package terminal

import (
	"reflect"
	"slices"
	"time"

	"github.com/Zen1th53/marshal/internal/terminal/screen"
)

// enginesAgain is the pause before the engines are asked again while one of them has
// more to tell.
const enginesAgain = 500 * time.Millisecond

// askEngines asks for the engines after a pause, and again as long as one of them has
// Coming. What is known already is shown and can be chosen meanwhile. All of it counts as
// one asking, that of the given number; a later one takes its place. p is the page that
// waits for it, or nil.
func (w *window) askEngines(list int, p *page, pause time.Duration) {
	w.later(func() func() {
		if pause > 0 {
			select {
			case <-time.After(pause):
			case <-w.ctx.Done():
			}
		}
		engines, choice, err := w.needs.Engines(w.ctx)
		var second Choice
		if err == nil && w.asksNext() {
			second = w.needs.Two.Next(w.ctx)
		}
		coming := err == nil && slices.ContainsFunc(engines, func(e Engine) bool { return e.Coming })
		return func() {
			if coming && (list == w.lists || w.listing == 1) { // the last one that still asks goes on
				w.askEngines(list, p, enginesAgain)
			} else if w.listing--; w.listing == 0 { // what a reply still waits for says so again
				w.progressed("")
			}
			if p != nil {
				p.waiting = false
			}
			switch {
			case err != nil:
				if p != nil {
					p.failed = "The engines could not be listed."
				}
				if w.listing == 0 {
					w.takeEngines(withoutMore(w.engines), w.choice)
				}
			case list >= w.listed: // else a newer list was faster
				if p != nil {
					p.failed = ""
				}
				w.listed = list
				if coming {
					engines = w.besideKnown(engines)
				} else {
					w.complete = true
				}
				// Also a later list brings it, when that one is faster or the first one failed.
				if list >= w.freshList && w.untouched() {
					if choice.EngineID != "" && !w.unsent {
						w.picks = 0
					}
					if w.asksNext() {
						w.takeNext(second)
					}
				}
				w.takeEngines(engines, choice)
			}
		}
	})
}

// asksNext reports whether another window can choose the second model for this one. Without
// Choose it could be neither changed nor taken away here.
func (w *window) asksNext() bool { return w.needs.Two.Next != nil && w.needs.Two.Choose != nil }

// untouched reports whether the conversation on the screen is a new one of which nothing
// has been sent, and nothing was chosen here for it since it began. A lead that was chosen
// before that, and has got no message yet, came along; see stillFresh.
func (w *window) untouched() bool {
	k := w.main
	return w.pairs == w.freshPairs && k.conversation == "" && k.turn == nil &&
		k.last.Text == "" && len(k.last.Files) == 0
}

// stillFresh reports whether nothing at all in a new conversation was chosen here.
func (w *window) stillFresh() bool { return w.untouched() && !w.unsent && !w.allowed.unsent }

// takeNext takes the second model that was chosen for the next new conversation, and lets
// go what was said about the two when there is none any more. A model that leads here by a
// choice of this window does not advise itself.
func (w *window) takeNext(second Choice) {
	if lead := w.present(); w.picks > 0 && second.EngineID == lead.EngineID && w.whole(second).ModelID == lead.ModelID {
		second = Choice{}
	}
	if second == w.second {
		return
	}
	if w.second = second; !w.paired() {
		w.who, w.discuss, w.choosing = Both, false, false
	}
	w.moved = w.now() // a click must not press what has just come there
}

// withoutMore is what stays of a list when nothing more comes: an engine that has not told all
// until then did not answer, and is left out as from a whole list.
func withoutMore(engines []Engine) []Engine {
	return slices.DeleteFunc(slices.Clone(engines), func(e Engine) bool { return e.Coming })
}

// besideKnown is a list with more to come, without taking away what an earlier one has told.
func (w *window) besideKnown(engines []Engine) []Engine {
	var all []Engine
	for _, e := range engines {
		if known := w.engine(e.ID); e.Coming && known.ID != "" && !known.Coming {
			e = known
		} else if e.Coming && known.ID == "" && len(e.Models) == 0 && w.complete {
			continue // it was left out of the whole list, and nothing new is known of it
		}
		all = append(all, e)
	}
	return all
}

// takeEngines shows a list of the engines. The open page stays where the user has it.
func (w *window) takeEngines(engines []Engine, choice Choice) {
	settle, changed := func() {}, !reflect.DeepEqual(engines, w.engines)
	if w.page != nil && w.page.ofEngines() {
		settle = w.page.hold(w)
	}
	w.engines = engines
	if w.picks == 0 && w.main.conversation == "" { // else what is on the screen stays
		w.choice = choice
	}
	w.rename()
	w.beginsIn()
	settle()
	// A click must not press what has just come there. A page that says the same as before
	// takes no click away.
	if p := w.page; changed && p != nil && (p.ofEngines() || !reflect.DeepEqual(p.shown, p.preview(w, w.possible()).Rows)) {
		w.moved = w.now()
	}
	if changed && w.listing == 0 && w.page != nil && w.page.kind == enginesPage {
		w.askStates() // by its models an engine tells whether somebody is signed in
	}
}

// hold remembers the row at the top of the page and the one the keys stand on. What it
// returns finds them again among the rows that have come since. The present choice is
// brought into view when it was not there before, unless the user has moved the page.
func (p *page) hold(w *window) func() {
	first, selected, keys, show := p.first, p.selected, p.keys, p.show
	marked, before := p.marked(w), rowNames(p.view(w, w.possible()).Rows)
	return func() {
		mark, after := p.marked(w), rowNames(p.view(w, w.possible()).Rows)
		p.selected, p.keys, p.show = selected, keys, show // looking at the rows can move them
		if keys && selected < len(before) {
			p.selected = slices.Index(after, before[selected])
			p.keys = p.selected >= 0
			p.selected = max(p.selected, 0)
		}
		if first == 0 {
			if marked < 0 && !keys {
				p.show = mark
			}
			return
		}
		for i := first; i < len(before); i++ {
			if at := slices.Index(after, before[i]); at >= 0 {
				p.first = max(at-(i-first), 0)
				return
			}
		}
	}
}

// rowNames are the rows by what they say and the head they stand under: their places change.
func rowNames(rows []screen.Row) []string {
	names, head := make([]string, len(rows)), ""
	for i, r := range rows {
		if r.Head {
			head = r.Label
		}
		names[i] = head + "\n" + r.Label
	}
	return names
}

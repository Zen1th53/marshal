package terminal

import (
	"github.com/Zen1th53/marshal/internal/terminal/screen"
)

// A page lies over the conversation or, where the window is large enough, stands
// beside or below it. Then the conversation can be read and written on.

const turnPage = "screen.turn"

// placed is where a page stands now.
func (w *window) placed() screen.Place { return screen.Fits(w.place, w.cols, w.rows) }

// nextPlace is where a click on the button of a page puts it.
func (w *window) nextPlace() screen.Place {
	for i := 1; i <= 2; i++ {
		if p := (w.placed() + screen.Place(i)) % 3; p == screen.Over || screen.Fits(p, w.cols, w.rows) == p {
			return p
		}
	}
	return screen.Over
}

// turnButton is that button; there is none when the page fits nowhere else.
func (w *window) turnButton() screen.Button {
	next := w.nextPlace()
	if next == w.placed() {
		return screen.Button{}
	}
	return screen.Button{ID: turnPage, Label: [...]string{screen.Over: "On top", screen.Beside: "Beside", screen.Below: "Below"}[next]}
}

// toBox reports whether the keys go to the message box: there is no page, or one
// that leaves room for it and the user has clicked the box since.
func (w *window) toBox() bool {
	return w.page == nil || w.boxed && w.placed() != screen.Over
}

// covers reports whether an open page hides the conversation.
func (w *window) covers() bool { return w.page != nil && w.placed() == screen.Over }

// leaveMention closes the list of files that came with an @, before anything else
// takes its place or reads the message.
func (w *window) leaveMention() {
	if w.page != nil && w.page.mention {
		w.closePage()
	}
}

// closePage closes the open page. What was typed after an @ without choosing a
// file is text like any other.
func (w *window) closePage() {
	if p := w.page; p != nil && p.mention && !p.nameFile {
		w.draft.Insert(p.find.String())
	}
	w.page, w.boxed = nil, false
}

package terminal

import (
	"slices"

	"github.com/Zen1th53/marshal/internal/terminal/screen"
)

// The reviews of changes that no worker made. They are kept, so they are here after a restart
// too, also when what they were about is merged or gone.

// ownReviews reads them, the newest first. Without them the changes are shown all the same.
func (w *window) ownReviews() ([]OwnReview, error) {
	if w.needs.Work.OwnReviews == nil {
		return nil, nil
	}
	return w.needs.Work.OwnReviews()
}

// reviewItems list them.
func (w *window) reviewItems(all []OwnReview) []row {
	if len(all) == 0 {
		return nil
	}
	rows := []row{gap(), title("The reviews of them")}
	for _, r := range all {
		found := "nothing is wrong"
		if n := len(r.Review.Findings); n > 0 {
			found = count(n, "finding", "findings")
		}
		rows = append(rows, item(r.Name, found+"  "+w.clock(r.Review.At), func() { w.openOwnReview(r, w.openSources) }))
	}
	return rows
}

func (w *window) openOwnReview(r OwnReview, back func()) {
	w.openSheet(&sheet{title: "Review: " + oneLine(r.Name), wide: true, back: back, rows: func(width int) []row {
		rows := w.reviewRows(&r.Review, width)
		return append(append(rows, gap()), words("It is about these changes as they were then.", screen.Quiet, 0, width)...)
	}})
}

// showOwnReview opens the newest review of a source; the list of all when there is none, or
// when it is not known of which source it is.
func (w *window) showOwnReview(source string) {
	w.openSources()
	p := w.page
	w.later(func() func() {
		all, _ := w.ownReviews()
		at := slices.IndexFunc(all, func(r OwnReview) bool { return r.ID == source })
		return func() {
			if at >= 0 && w.page == p {
				w.openOwnReview(all[at], w.openSources)
			}
		}
	})
}

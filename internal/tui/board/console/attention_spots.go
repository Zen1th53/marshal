package console

import "strings"

// Spot is a word of the painted card that takes a click, in cells of the lines
// Render or Diff returned.
type Spot struct {
	Row, From, To int
	Key           string
}

const (
	SpotConfirm = "enter"   // the answer the card asks to confirm
	SpotCancel  = "esc"     // puts that answer away
	SpotEdit    = "edit"    // the text of a reason: the keys go to it
	SpotCorrect = "correct" // the place that says how to type a correction
	SpotDiff    = "d"       // opens or closes the diff
	SpotBack    = "["       // the file before
	SpotNext    = "]"       // the next file
	SpotMore    = "more"    // reads on, and begins again after the end
)

// cardIndent is where the text of a card begins, after its margin and border.
const cardIndent = 4

// Decides reports whether a click on the spot answers something.
func (s Spot) Decides() bool { return s.Key == SpotConfirm || s.Key == SpotCancel }

// Spots are the clickable words of the card, and DiffSpots those of the diff
// drawn beside it.
func (a *Attention) Spots() []Spot {
	if !a.shown {
		return nil
	}
	return a.spots
}

func (a *Attention) DiffSpots() []Spot { return a.diffSpots }

func (a *Attention) moveSpots(rows, cells int) {
	for i := range a.spots {
		a.spots[i].Row += rows
		a.spots[i].From += cells
		a.spots[i].To += cells
	}
}

// nameSpot is the name of the open file: a click shows the next one.
func (a *Attention) nameSpot(row, from, width int) []Spot {
	if len(a.current().Files) < 2 {
		return nil
	}
	return []Spot{{Row: row, From: from, To: from + width - 1, Key: SpotNext}}
}

// keySpots finds the keys of a diff in the line that lists them.
func (a *Attention) keySpots(r threadRow, row, from, width int) []Spot {
	line := r.text + r.suffix
	var out []Spot
	for _, k := range []struct{ words, key string }{
		{"j/k more", SpotMore}, {"[ ", SpotBack}, {"] files", SpotNext}, {"esc close", SpotDiff}, {"tab d close diff", SpotDiff},
	} {
		if at := strings.Index(line, k.words); at >= 0 && at+len(k.words) <= width {
			out = append(out, Spot{Row: row, From: from + at, To: from + at + len(k.words), Key: k.key})
		}
	}
	return out
}

// where adds the line that says how to answer what the card has no key for.
func (a *Attention) where(text string, width int, rows *[]threadRow, spot func(string, int, int)) {
	l := ThreadLayout{view: ThreadView{Cols: width + 2}}
	l.wrap(ThreadScroll{}, text, "", threadDim)
	if a.current().Card.Kind == "requirements" {
		spot(SpotCorrect, 0, width)
	}
	*rows = append(*rows, l.rows...)
}

// Press is a click on a spot of the card with this target.
func (a *Attention) Press(target AttentionID, key string) {
	if !a.shown || a.Target() != target {
		return
	}
	files := len(a.current().Files)
	switch key {
	case SpotConfirm:
		if a.choice.ID != "" {
			a.submit()
		}
	case SpotCancel:
		a.cancel()
	case SpotDiff:
		if files > 0 {
			a.diff, a.offset = !a.diff, 0
		}
	case SpotBack, SpotNext:
		if a.diff && files > 1 {
			a.diffRows, a.offset = nil, 0
			a.file = attentionStep(a.file, files, key == SpotNext)
		}
	case SpotMore:
		if a.offset >= a.limit {
			a.offset = 0
		} else {
			a.offset = min(a.limit, a.offset+a.page)
		}
	}
}

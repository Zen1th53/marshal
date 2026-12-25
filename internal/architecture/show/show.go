package show

import (
	"errors"
	"slices"
)

// Map is what is drawn.
type Map struct {
	Parts []Part
	Lines []Line
	Areas []Area
}

// Part has only the number of its own files.
type Part struct {
	ID, Name, Does, Parent string
	Files                  int
}

// Line joins two parts.
type Line struct {
	ID, From, To, Label string
	Stated              bool
}

// Area is a named group of parts.
type Area struct {
	ID, Name string
	Parts    []string
}

// Drawing is what a window draws. It has no positions: the window places it.
type Drawing struct {
	Parts []Box
	Lines []Edge
	Areas []Area // with the boxes of this level that its parts are or lie in
}

// Box is a part as it is drawn.
type Box struct {
	ID, Name, Does string
	Files          int // with those of the parts in it
	Inner          int // how many parts are directly in it
}

// Edge is a line as it is drawn: between two boxes of this level. FromPart and
// ToPart are its real ends, which may lie deeper.
type Edge struct {
	ID, From, To, Label string
	FromPart, ToPart    string
	Stated              bool
}

// Draw computes one level of the map. inside is the part whose inner parts are
// drawn; "" is the top.
func Draw(m Map, inside string) (Drawing, error) {
	parts := map[string]Part{}
	for _, p := range m.Parts {
		parts[p.ID] = p
	}
	if _, ok := parts[inside]; inside != "" && !ok {
		return Drawing{}, errors.New("this part is no longer on the map")
	}
	// box is the part of this level that a part is or lies in, or "".
	box := func(id string) string {
		for ; parts[id].ID != ""; id = parts[id].Parent {
			if parts[id].Parent == inside {
				return id
			}
		}
		return ""
	}
	var d Drawing
	at := map[string]int{}
	for _, p := range m.Parts {
		if p.Parent == inside {
			at[p.ID] = len(d.Parts)
			d.Parts = append(d.Parts, Box{ID: p.ID, Name: p.Name, Does: p.Does})
		}
	}
	for _, p := range m.Parts {
		if i, ok := at[box(p.ID)]; ok {
			d.Parts[i].Files += p.Files
			if p.Parent == d.Parts[i].ID {
				d.Parts[i].Inner++
			}
		}
	}
	for _, l := range m.Lines {
		if from, to := box(l.From), box(l.To); from != "" && to != "" && from != to {
			d.Lines = append(d.Lines, Edge{ID: l.ID, From: from, To: to, Label: l.Label, FromPart: l.From, ToPart: l.To, Stated: l.Stated})
		}
	}
	for _, a := range m.Areas {
		here := Area{ID: a.ID, Name: a.Name}
		for _, id := range a.Parts {
			if b := box(id); b != "" && !slices.Contains(here.Parts, b) {
				here.Parts = append(here.Parts, b)
			}
		}
		if len(here.Parts) > 0 {
			d.Areas = append(d.Areas, here)
		}
	}
	return d, nil
}

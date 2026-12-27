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
	Package             bool
}

// Area is a named group of parts.
type Area struct {
	ID, Name string
	Parts    []string
}

// Drawing is what a window draws. It has no positions: the window places it.
type Drawing struct {
	Parts []Box
	Lines []Line // between the boxes on this level
	Areas []Area // with the boxes of this level that its parts are or lie in
}

// Box is a part as it is drawn.
type Box struct {
	ID, Name, Does string
	Files          int // with those of the parts in it
	Inner          int // how many parts are directly in it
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
		if id == inside {
			return id
		}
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
			if inside != "" && (from == inside || to == inside) {
				if _, ok := at[inside]; !ok {
					p := parts[inside]
					at[inside] = len(d.Parts)
					d.Parts = append(d.Parts, Box{ID: inside, Name: p.Name + " itself", Does: p.Does, Files: p.Files})
				}
			}
			l.From, l.To = from, to
			d.Lines = append(d.Lines, l)
		}
	}
	for _, a := range m.Areas {
		here := Area{ID: a.ID, Name: a.Name}
		for _, id := range a.Parts {
			if b := box(id); b != "" && b != inside && !slices.Contains(here.Parts, b) {
				here.Parts = append(here.Parts, b)
			}
		}
		if len(here.Parts) > 0 {
			d.Areas = append(d.Areas, here)
		}
	}
	return d, nil
}

package show

import (
	"errors"
	"slices"
)

// Map is what is drawn.
type Map struct {
	Parts    []Part
	Lines    []Line
	Areas    []Area
	Problems []Problem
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

// Problem is a finding on a part or a line.
type Problem struct{ Part, Line string }

// The layers. One that is off is still seen on what is chosen.
const (
	Lines    = "lines"
	Areas    = "areas"
	Problems = "problems"
)

// Options say what the user looks at.
type Options struct {
	Inside string   // the part whose inner parts are drawn; "" is the top
	Layers []string // those that are on
	Chosen string   // the id of a part or a line, or ""
}

// Drawing is what a window draws. It has no positions: the window places it.
type Drawing struct {
	Inside string
	Path   []Step // from the top to Inside
	Layers []Layer
	Parts  []Box
	Lines  []Edge
	Areas  []Group
	Beyond []Exit // lines that leave this level
}

// Step is one part on the way down.
type Step struct{ ID, Name string }

// Layer is one switch.
type Layer struct {
	ID, Name string
	On       bool
}

// Box is a part as it is drawn.
type Box struct {
	ID, Name, Does string
	Files          int  // with those of the parts in it
	Inner          int  // how many parts are directly in it
	Lit, Dim       bool // both false when nothing is chosen
	Problems       int  // with those inside
	ShowProblems   bool
}

// Edge is a line as it is drawn: between two boxes of this level. FromPart and
// ToPart are its real ends, which may lie deeper.
type Edge struct {
	ID, From, To, Label string
	FromPart, ToPart    string
	Stated              bool
	Shown, Lit          bool
	Problems            int
	ShowProblems        bool
}

// Group is an area on this level.
type Group struct {
	ID, Name string
	Parts    []string
	Shown    bool
}

// Exit is a line to a part outside this level.
type Exit struct {
	Line   string
	Box    string // the box of this level
	Part   string // the part on the other side
	Name   string
	Out    bool   // it goes from the box to the part
	Inside string // the level on which that part is drawn
}

// Draw computes one level of the map.
func Draw(m Map, o Options) (Drawing, error) {
	parts := map[string]Part{}
	for _, p := range m.Parts {
		parts[p.ID] = p
	}
	if _, ok := parts[o.Inside]; o.Inside != "" && !ok {
		return Drawing{}, errors.New("this part is no longer on the map")
	}
	on := func(layer string) bool { return slices.Contains(o.Layers, layer) }
	d := Drawing{Inside: o.Inside, Layers: []Layer{
		{Lines, "Connections", on(Lines)}, {Areas, "Areas", on(Areas)}, {Problems, "Problems", on(Problems)}}}
	for id := o.Inside; id != ""; id = parts[id].Parent {
		d.Path = append(d.Path, Step{id, parts[id].Name})
	}
	slices.Reverse(d.Path)

	// box is the part of this level that a part is or lies in, or "".
	box := func(id string) string {
		for ; parts[id].ID != ""; id = parts[id].Parent {
			if parts[id].Parent == o.Inside {
				return id
			}
		}
		return ""
	}
	at := map[string]int{}
	for _, p := range m.Parts {
		if p.Parent == o.Inside {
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
	onLine := map[string]int{}
	for _, p := range m.Problems {
		if p.Line != "" {
			onLine[p.Line]++
		} else if i, ok := at[box(p.Part)]; ok {
			d.Parts[i].Problems++
		}
	}
	lit := map[string]bool{}
	chosenBox := box(o.Chosen)
	if chosenBox != "" {
		lit[chosenBox] = true
	}
	for _, l := range m.Lines {
		from, to := box(l.From), box(l.To)
		switch {
		case from != "" && to != "" && from != to:
			e := Edge{ID: l.ID, From: from, To: to, Label: l.Label, FromPart: l.From, ToPart: l.To, Stated: l.Stated, Problems: onLine[l.ID]}
			e.Lit = o.Chosen != "" && (l.ID == o.Chosen || chosenBox != "" && (from == chosenBox || to == chosenBox))
			e.Shown = on(Lines) || e.Lit
			e.ShowProblems = e.Problems > 0 && (on(Problems) || e.Lit)
			if e.Lit {
				lit[from], lit[to] = true, true
			}
			d.Lines = append(d.Lines, e)
		case from != "" && to == "" && l.To != o.Inside:
			d.Beyond = append(d.Beyond, Exit{l.ID, from, l.To, parts[l.To].Name, true, parts[l.To].Parent})
		case from == "" && to != "" && l.From != o.Inside:
			d.Beyond = append(d.Beyond, Exit{l.ID, to, l.From, parts[l.From].Name, false, parts[l.From].Parent})
		}
	}
	for i := range d.Parts {
		b := &d.Parts[i]
		b.Lit = lit[b.ID]
		b.Dim = len(lit) > 0 && !b.Lit
		b.ShowProblems = b.Problems > 0 && (on(Problems) || b.ID == chosenBox)
	}
	for _, a := range m.Areas {
		g := Group{ID: a.ID, Name: a.Name, Shown: on(Areas)}
		for _, id := range a.Parts {
			if b := box(id); b != "" && !slices.Contains(g.Parts, b) {
				g.Parts = append(g.Parts, b)
			}
		}
		g.Shown = g.Shown || slices.Contains(g.Parts, chosenBox)
		if len(g.Parts) > 0 {
			d.Areas = append(d.Areas, g)
		}
	}
	return d, nil
}

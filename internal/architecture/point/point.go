package point

import (
	"errors"
	"fmt"
	"slices"
	"strings"
)

// ErrChanged refuses a selection made on another revision.
var ErrChanged = errors.New("the map changed; choose again")

// Selection is what was chosen on the drawn map.
type Selection struct {
	Kind         string   // "part", "line" or "area"
	ID           string   // of the part or the line
	Parts, Lines []string // of an area: every part touched and every line crossed
	Revision     int
	Digest       string
}

// OnlyLines reports whether no part was chosen: one line, or an area that only
// crosses lines. Such a selection needs the uses.
func (s Selection) OnlyLines() bool {
	return s.Kind == "line" || s.Kind == "area" && len(s.Parts) == 0
}

// Map is what is needed of the map.
type Map struct {
	Revision int
	Digest   string
	Parts    []Part
	Lines    []Line
}

// Line joins two parts.
type Line struct {
	ID, From, To, Label string
	Stated              bool
	Package             bool // both parts are in one Go package
}

// Use is one use between two files.
type Use struct {
	From string
	Line int
	Name string
	To   []string

	Package bool // between files of one Go package
}

// Place is an exact place.
type Place struct {
	Part     string // its name
	File     string
	From, To int
	Why      string // "" for a file that simply belongs to the part
}

// Places is what a selection stands for.
type Places struct {
	Places []Place
	Named  []Place // things in these files that the user's sentence names
	Gone   []string
	Text   string // to put in front of the user's message
}

// Files checks a selection and returns the files of its parts, and of the parts
// in them, each once.
func Files(m Map, s Selection) ([]string, error) {
	parts, _, err := chosen(m, s)
	if err != nil {
		return nil, err
	}
	var out []string
	for _, p := range parts {
		out = append(out, p.Files...)
	}
	return out, nil
}

// Scope includes both endpoints even for a frame that also touches boxes.
func Scope(m Map, s Selection) ([]string, error) {
	parts, crossed, err := chosen(m, s)
	if err != nil {
		return nil, err
	}
	selected := make(map[string]bool, len(parts))
	for _, p := range parts {
		selected[p.ID] = true
	}
	var ends []string
	for _, l := range crossed {
		ends = append(ends, l.From, l.To)
	}
	parent := parents(m)
	var ids []string
	for _, p := range m.Parts {
		if selected[p.ID] || within(parent, p.ID, ends) {
			ids = append(ids, p.ID)
		}
	}
	return ids, nil
}

// Resolve turns a selection into exact places. lines tells how many lines a file
// has now, and false when it is gone.
func Resolve(m Map, s Selection, uses []Use, named []Place, lines func(file string) (int, bool)) (Places, error) {
	parts, crossed, err := chosen(m, s)
	if err != nil {
		return Places{}, err
	}
	out := Places{Named: named}
	owner := map[string]Part{}
	for _, p := range parts {
		for _, f := range p.Files {
			owner[f] = p
		}
	}
	for i, n := range out.Named {
		out.Named[i].Part = owner[n.File].Name
	}
	// For lines alone, the places where one end uses the other are more exact than
	// all files. A line without such places stands for the files of both ends.
	whole := []string{}
	if s.OnlyLines() {
		for _, l := range crossed {
			found := along(m, l, uses, owner)
			if len(found) == 0 {
				whole = append(whole, l.From, l.To)
			}
			for _, p := range found {
				if !slices.Contains(out.Places, p) {
					out.Places = append(out.Places, p)
				}
			}
		}
	}
	for _, p := range parts {
		all := !s.OnlyLines() || within(parents(m), p.ID, whole)
		for _, f := range p.Files {
			n, ok := lines(f)
			if !ok {
				out.Gone = append(out.Gone, f)
			} else if all {
				out.Places = append(out.Places, Place{Part: p.Name, File: f, From: min(1, n), To: n})
			}
		}
	}
	out.Places = slices.DeleteFunc(out.Places, func(p Place) bool { return slices.Contains(out.Gone, p.File) })
	out.Text = write(m, s, parts, crossed, out)
	return out, nil
}

func chosen(m Map, s Selection) ([]Part, []Line, error) {
	if s.Revision != m.Revision || s.Digest != m.Digest {
		return nil, nil, ErrChanged
	}
	parts, lines := s.Parts, s.Lines
	switch s.Kind {
	case "part":
		parts, lines = []string{s.ID}, nil
	case "line":
		parts, lines = nil, []string{s.ID}
	case "area":
		if len(parts)+len(lines) == 0 {
			return nil, nil, errors.New("there is nothing in this area; choose again")
		}
	default:
		return nil, nil, errors.New("choose a part, a line or an area")
	}
	var crossed []Line
	for _, id := range lines {
		i := slices.IndexFunc(m.Lines, func(l Line) bool { return l.ID == id })
		if i < 0 {
			return nil, nil, errors.New("this line is not on the map; choose again")
		}
		crossed = append(crossed, m.Lines[i])
	}
	if s.OnlyLines() {
		parts = nil
		for _, l := range crossed {
			parts = append(parts, l.From, l.To)
		}
	}
	parent := parents(m)
	for _, id := range parts {
		if _, ok := parent[id]; !ok {
			return nil, nil, errors.New("this part is not on the map; choose again")
		}
	}
	var out []Part
	for _, p := range m.Parts {
		if within(parent, p.ID, parts) {
			out = append(out, p)
		}
	}
	return out, crossed, nil
}

func parents(m Map) map[string]string {
	out := map[string]string{}
	for _, p := range m.Parts {
		out[p.ID] = p.Parent
	}
	return out
}

// within reports whether a part is one of these or lies in one of them.
func within(parent map[string]string, id string, these []string) bool {
	for ; id != ""; id = parent[id] {
		if slices.Contains(these, id) {
			return true
		}
	}
	return false
}

// along returns where the code of one end uses the other end.
func along(m Map, l Line, uses []Use, owner map[string]Part) []Place {
	parent := parents(m)
	var out []Place
	for _, u := range uses {
		from, ok := owner[u.From]
		if !ok || u.Package != l.Package || !within(parent, from.ID, []string{l.From}) {
			continue
		}
		for _, to := range u.To {
			if p, ok := owner[to]; ok && within(parent, p.ID, []string{l.To}) {
				out = append(out, Place{Part: from.Name, File: u.From, From: u.Line, To: u.Line, Why: "uses " + u.Name + " of " + to})
				break
			}
		}
	}
	return out
}

const mostWritten = 400

func write(m Map, s Selection, parts []Part, crossed []Line, found Places) string {
	names := map[string]string{}
	for _, p := range m.Parts {
		names[p.ID] = p.Name
	}
	var b strings.Builder
	switch s.Kind {
	case "part":
		fmt.Fprintf(&b, "The user chose the part %q on the project's map.\n", names[s.ID])
	case "line":
		fmt.Fprintf(&b, "The user chose the line from %q to %q on the project's map.\n", names[crossed[0].From], names[crossed[0].To])
		if crossed[0].Stated {
			b.WriteString("This connection is stated. The code does not show it.\n")
		}
	default:
		b.WriteString("The user chose an area on the project's map.\n")
		for i, l := range crossed {
			if i == 0 {
				b.WriteString("Lines in it:\n")
			}
			if l.Stated {
				fmt.Fprintf(&b, "- %q is said to use %q (stated, the code does not show it)", names[l.From], names[l.To])
			} else {
				fmt.Fprintf(&b, "- %q uses %q", names[l.From], names[l.To])
			}
			if l.Label != "" {
				b.WriteString(": " + l.Label)
			}
			b.WriteByte('\n')
		}
	}
	if len(found.Named) > 0 {
		b.WriteString("Named in the message and found here:\n")
		for _, p := range found.Named {
			fmt.Fprintf(&b, "- %s:%d-%d (%s)\n", p.File, p.From, p.To, p.Why)
		}
	}
	part, written := "", 0
	for _, p := range found.Places {
		if written == mostWritten {
			fmt.Fprintf(&b, "and %d more places\n", len(found.Places)-written)
			break
		}
		if p.Part != part || written == 0 {
			part = p.Part
			fmt.Fprintf(&b, "Part %q:\n", part)
		}
		fmt.Fprintf(&b, "- %s:%d-%d", p.File, p.From, p.To)
		if p.Why != "" {
			b.WriteString(" (" + p.Why + ")")
		}
		b.WriteByte('\n')
		written++
	}
	for i, f := range found.Gone {
		if i == 0 {
			b.WriteString("On the map, but no longer in the project:\n")
		}
		b.WriteString("- " + f + "\n")
	}
	b.WriteString("The user's message is about exactly these places.\n")
	return b.String()
}

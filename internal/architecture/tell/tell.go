package tell

import (
	"fmt"
	"slices"
	"strings"
)

// Map is a map to tell about.
type Map struct {
	Title    string
	Revision int
	Accepted bool
	Made     string
	Parts    []Part
	Lines    []Line
}

// Part is a piece of the project.
type Part struct {
	ID, Name, Does, Parent string
	Files                  []string
	Functions              []string // one sentence each
	Builder                string   // whom the user chose to build it, or ""
}

// Line says that one part uses another.
type Line struct {
	From, To, Label string
	Stated          bool
	Package         bool // a use inside one Go package, no import
}

func (m Map) part(id string) *Part {
	for i := range m.Parts {
		if m.Parts[i].ID == id {
			return &m.Parts[i]
		}
	}
	return nil
}

func (m Map) named(id string) string {
	if p := m.part(id); p != nil {
		return fmt.Sprintf("%s (%s)", p.Name, p.ID)
	}
	return id
}

// Head says which map this is.
func Head(m Map) string {
	state := "accepted by the user"
	if !m.Accepted {
		state = "a draft that the user did not accept"
	}
	return fmt.Sprintf("Map %q, revision %d, %s.", m.Title, m.Revision, state)
}

// Whole tells every part, each below the one it lies in, and then the lines.
func Whole(m Map) []string {
	var out []string
	var below func(parent, indent string)
	below = func(parent, indent string) {
		for _, p := range m.Parts {
			if p.Parent == parent {
				out = append(out, fmt.Sprintf("%s%s (%s): %s %d files%s", indent, p.Name, p.ID, p.Does, len(p.Files), p.builder("; ")))
				below(p.ID, indent+"  ")
			}
		}
	}
	below("", "")
	for _, l := range m.Lines {
		out = append(out, m.line(l))
	}
	return out
}

func (p Part) builder(before string) string {
	if p.Builder == "" {
		return ""
	}
	return before + "the user wants it built by " + p.Builder
}

func (m Map) line(l Line) string {
	s := m.named(l.From) + " uses " + m.named(l.To)
	if l.Label != "" {
		s += ": " + l.Label
	}
	if l.Stated {
		s += " (stated; the code does not show it)"
	}
	return s
}

// Find returns the id of the part with this id or name.
func Find(m Map, name string) (string, error) {
	var near []string
	for _, p := range m.Parts {
		if p.ID == name || strings.EqualFold(p.Name, name) {
			return p.ID, nil
		}
		if strings.Contains(strings.ToLower(p.Name+" "+p.ID), strings.ToLower(name)) {
			near = append(near, m.named(p.ID))
		}
	}
	if len(near) > 0 {
		return "", fmt.Errorf("there is no part %q; did you mean %s?", name, strings.Join(near[:min(5, len(near))], ", "))
	}
	return "", fmt.Errorf("there is no part %q on this map; project_map without arguments lists them", name)
}

// Owner returns the id of the part that a file belongs to, or "".
func Owner(m Map, file string) string {
	for _, p := range m.Parts {
		if slices.Contains(p.Files, file) {
			return p.ID
		}
	}
	return ""
}

// One tells everything about one part.
func One(m Map, id string) []string {
	p := m.part(id)
	if p == nil {
		return nil
	}
	out := []string{m.named(id) + ": " + p.Does}
	if p.Parent != "" {
		out = append(out, "It lies in "+m.named(p.Parent)+".")
	}
	if p.Builder != "" {
		out = append(out, p.builder(""))
	}
	for _, x := range m.Parts {
		if x.Parent == id {
			out = append(out, "In it lies "+m.named(x.ID)+": "+x.Does)
		}
	}
	for _, l := range m.Lines {
		if l.From == id || l.To == id {
			out = append(out, m.line(l))
		}
	}
	out = append(out, p.Functions...)
	for _, f := range p.Files {
		out = append(out, "file "+f)
	}
	return out
}

// Changed tells what differs from the revision before. part, if not "", leaves out
// what does not touch that part.
func Changed(before, now Map, part string) []string {
	var out []string
	for _, p := range now.Parts {
		if part != "" && p.ID != part {
			continue
		}
		had := before.part(p.ID)
		if had == nil {
			out = append(out, "new part "+now.named(p.ID))
			continue
		}
		var what []string
		if had.Name != p.Name {
			what = append(what, fmt.Sprintf("it was called %q", had.Name))
		}
		if had.Does != p.Does {
			what = append(what, "what it does is told anew")
		}
		if had.Parent != p.Parent {
			what = append(what, "it lies elsewhere")
		}
		if more, less := missing(p.Files, had.Files), missing(had.Files, p.Files); more+less > 0 {
			what = append(what, fmt.Sprintf("%d files came and %d went", more, less))
		}
		if len(what) > 0 {
			out = append(out, now.named(p.ID)+": "+strings.Join(what, ", "))
		}
	}
	for _, p := range before.Parts {
		if (part == "" || p.ID == part) && now.part(p.ID) == nil {
			out = append(out, "the part "+before.named(p.ID)+" went")
		}
	}
	joins := func(m Map, l Line) bool {
		return slices.ContainsFunc(m.Lines, func(x Line) bool { return x.From == l.From && x.To == l.To && x.Package == l.Package })
	}
	for _, l := range now.Lines {
		if (part == "" || l.From == part || l.To == part) && !joins(before, l) {
			out = append(out, "new line: "+now.line(l))
		}
	}
	for _, l := range before.Lines {
		if (part == "" || l.From == part || l.To == part) && !joins(now, l) {
			out = append(out, "the line went: "+before.line(l))
		}
	}
	return out
}

// missing counts what is in a and not in b.
func missing(a, b []string) int {
	there := map[string]bool{}
	for _, x := range b {
		there[x] = true
	}
	n := 0
	for _, x := range a {
		if !there[x] {
			n++
		}
	}
	return n
}

// mostWritten is how many bytes one answer has, more or less.
const mostWritten = 20_000

// Page puts one page of lines below a heading and says where the next one begins.
func Page(head string, lines []string, offset, limit int) string {
	if limit <= 0 {
		limit = 100
	}
	limit = min(limit, 200)
	var b strings.Builder
	b.WriteString(head + "\n")
	at := min(offset, len(lines))
	for first := at; at < len(lines) && at < first+limit && b.Len() < mostWritten; at++ {
		line := lines[at]
		if len(line) > 2000 {
			line = strings.ToValidUTF8(line[:2000], "") + " (cut)"
		}
		b.WriteString(line + "\n")
	}
	if at < len(lines) {
		fmt.Fprintf(&b, "%d lines in all; the next page has offset %d.\n", len(lines), at)
	}
	return b.String()
}

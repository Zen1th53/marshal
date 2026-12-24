package choices

import (
	"bytes"
	"context"
)

// Group is a heading with its settings.
type Group struct {
	Heading  string
	Settings []Setting
}

// Setting is one control as it is now.
type Setting struct {
	ID, Title, Why string
	Kind           Kind
	Parts          []Part // empty for Items
	Words          string // the present value in words; "" for Items
	Default        bool   // the present value is the default
	From           From
	PerProject     bool   // this project may have its own value
	Note           string // one plain sentence when something is missing
	Value          []byte // as it is saved
}

// Part is a row of options of which one is chosen.
type Part struct {
	Title   string // "" when the control has only one part
	Options []Option
	About   map[string]string // what an option does, by its id; nil when nothing is said
}

// List returns all settings under their headings. It is usable also when there
// is an error.
func (b *Box) List(o Offer, m Menus) (groups []Group, problem error) {
	for _, c := range controls {
		if c.hidden {
			continue
		}
		data, from, err := b.Value(c.id)
		if err != nil {
			problem = err
		}
		s := Setting{ID: c.id, Title: c.title, Why: c.why, Kind: c.kind, Value: data, From: from,
			Default: bytes.Equal(data, b.first(c)), PerProject: c.perProject && b.project.Put != nil}
		switch c.id {
		case Start:
			start := ReadStart(data)
			s.Parts, s.Words, s.Note = start.parts(o), start.words(), o.note
		case Permissions:
			saved := ReadAllowed(data)
			s.Parts, s.Words, s.Note = allowedParts(saved, m), allowedWords(saved), m.note
		case StatusLine: // the father adds its items
		default:
			options := make([]Option, len(c.options))
			for i, option := range c.options {
				option.Chosen = option.ID == text(data)
				if option.Chosen {
					s.Words = option.Name
				}
				options[i] = option
			}
			s.Parts = []Part{{Options: options}}
		}
		if len(groups) == 0 || groups[len(groups)-1].Heading != c.heading {
			groups = append(groups, Group{Heading: c.heading})
		}
		g := &groups[len(groups)-1]
		g.Settings = append(g.Settings, s)
	}
	return groups, problem
}

// Chosen turns the id of an option into the value to keep. For Start and
// Permissions it asks the engines, so it may take long. For Permissions the value
// holds one engine only; Keep adds it to the others.
func Chosen(ctx context.Context, a Asked, id, option string) ([]byte, error) {
	c, _ := find(id)
	switch {
	case c.id == Start:
		s, err := a.Pick(ctx, option)
		return write(s), err
	case c.id == Permissions:
		one, err := a.pickMode(ctx, option)
		return write(one), err
	case c.offers(option):
		return write(option), nil
	}
	return nil, refuse("Marshal does not have this choice.")
}

// Text returns a saved value that is one of the fixed options.
func Text(data []byte) string { return text(data) }

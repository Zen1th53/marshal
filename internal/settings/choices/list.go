package choices

import (
	"bytes"
	"context"
	"fmt"
	"strings"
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

// List returns the settings of the page under their headings. It is usable also
// when there is an error.
func (b *Box) List(o Offered) (groups []Group, problem error) {
	for _, c := range controls {
		if c.hidden || c.later && !o.Shown[c.id] {
			continue
		}
		data, from, err := b.Value(c.id)
		if err != nil {
			problem = err
		}
		s := Setting{ID: c.id, Title: c.title, Why: c.why, Kind: c.kind, Value: data, From: from,
			Default: bytes.Equal(data, b.first(c)), PerProject: c.perProject && b.project.Put != nil}
		switch {
		case c.own != nil:
			s.Parts, s.Words, s.Note = c.own.draw(data, o)
			if c.id == Accounts && len(s.Parts) == 0 && s.Note == "" {
				continue // nobody has two accounts, so there is nothing to choose
			}
		case c.id == StatusLine: // the father adds its items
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
			if c.id == Memory && len(o.remembered) > 0 {
				s.Parts[0].About = map[string]string{"on": tells(o.remembered)}
			}
		}
		if len(groups) == 0 || groups[len(groups)-1].Heading != c.heading {
			groups = append(groups, Group{Heading: c.heading})
		}
		g := &groups[len(groups)-1]
		g.Settings = append(g.Settings, s)
	}
	return groups, problem
}

// tells names the first things that a conversation is told, and counts the rest.
func tells(titles []string) string {
	const most = 5
	if more := len(titles) - most; more > 0 {
		return strings.Join(titles[:most], ", ") + fmt.Sprintf(" and %d more", more)
	}
	return strings.Join(titles, ", ")
}

// Chosen turns the id of an option into the value for Keep. For a value of its own
// shape it asks the engines, so it may take long.
func Chosen(ctx context.Context, a Asked, id, option string) ([]byte, error) {
	c, _ := find(id)
	switch {
	case c.own != nil:
		return c.own.pick(ctx, a, option)
	case c.offers(option):
		return write(option), nil
	}
	return nil, refuse("Marshal does not have this choice.")
}

// Text returns a saved value that is one of the fixed options, or a command.
func Text(data []byte) string { return text(data) }

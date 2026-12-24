package statusline

import "slices"

// Ready is an arrangement that is taken with one click.
type Ready struct {
	ID, Name string
	Shows    string // the names of its items, in order
	Chosen   bool   // the line shows exactly this now
}

// arrangements are the ready ones after the first layout. An empty list of items
// stands for all.
var arrangements = []struct {
	id, name string
	items    []string
}{
	{"little", "Little", []string{"engine", "branch", "context"}},
	{"repository", "Repository", []string{"project", "branch", "engine", "context", "tokens"}},
	{"everything", "Everything", nil},
}

// Arrangements returns the ready arrangements.
func (l Line) Arrangements(data []byte) []Ready {
	now := l.Shown(data)
	ready := func(id, name string) Ready {
		layout, _ := l.Arrange(id)
		items, _ := l.Read(layout)
		return Ready{id, name, Words(items), slices.Equal(now, l.Shown(layout))}
	}
	all := []Ready{ready("usual", "Usual")}
	for _, a := range arrangements {
		all = append(all, ready(a.id, a.name))
	}
	return all
}

// Arrange returns the layout of a ready arrangement. The items that it does not
// show stand after the others, off.
func (l Line) Arrange(id string) (layout []byte, ok bool) {
	if id == "usual" {
		return l.Default(), true
	}
	for _, a := range arrangements {
		if a.id != id {
			continue
		}
		var items []Item
		for _, wanted := range a.items {
			for _, item := range l.known {
				if item.ID == wanted {
					item.On = true
					items = append(items, item)
				}
			}
		}
		for _, item := range l.known {
			if !slices.Contains(a.items, item.ID) {
				item.On = a.items == nil
				items = append(items, item)
			}
		}
		return save(items), true
	}
	return nil, false
}

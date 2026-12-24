package statusline

import "slices"

// Ready is an arrangement that is taken with one click.
type Ready struct {
	ID, Name, About string
	Chosen          bool // the line shows exactly this now
}

// arrangements are the ready ones after the first layout. An empty list of items
// stands for all.
var arrangements = []struct {
	id, name, about string
	items           []string
}{
	{"little", "Little", "Only the engine, the branch and how full the context is", []string{"engine", "branch", "context"}},
	{"repository", "Repository", "The project and its branch first", []string{"project", "branch", "engine", "context", "tokens"}},
	{"everything", "Everything", "All there is", nil},
}

// Arrangements returns the ready arrangements.
func (l Line) Arrangements(data []byte) []Ready {
	now := l.Shown(data)
	all := []Ready{{ID: "usual", Name: "Usual", About: "What Marshal shows at first", Chosen: slices.Equal(now, l.Shown(l.Default()))}}
	for _, a := range arrangements {
		ready, _ := l.Arrange(a.id)
		all = append(all, Ready{a.id, a.name, a.about, slices.Equal(now, l.Shown(ready))})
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

package statusline

import (
	"encoding/json"
	"slices"
	"strings"
)

// Item is one thing the status line can show, in the order of the line.
type Item struct {
	ID, Name       string
	On             bool
	Earlier, Later bool // whether it can still be moved that way
}

// known are all items in their first order, with what is on at first.
var known = []Item{
	{ID: "project", Name: "Project", On: true},
	{ID: "engine", Name: "Engine and model", On: true},
	{ID: "turn", Name: "State of the turn", On: true},
	{ID: "context", Name: "Context used", On: true},
	{ID: "limits", Name: "Limits left", On: true},
	{ID: "clock", Name: "Clock"},
}

// later are items that are there only when a window can fill them. All are off
// at first.
var later = []Item{
	{ID: "branch", Name: "Branch, changes and pull request"},
	{ID: "workers", Name: "Workers at work"},
	{ID: "resets", Name: "When limits are full again"},
	{ID: "tokens", Name: "Tokens"},
	{ID: "speed", Name: "Speed"},
}

// Line knows which items there are. Give New the later ones that can be filled.
type Line struct{ known []Item }

// New returns the line with the first items and those of the later ones that are
// named in filled.
func New(filled []string) Line {
	all := slices.Clone(known)
	for _, item := range later {
		if slices.Contains(filled, item.ID) {
			all = append(all, item)
		}
	}
	return Line{all}
}

// kept is an item as it is saved. Items that are off keep their place.
type kept struct {
	ID string `json:"id"`
	On bool   `json:"on"`
}

// Default returns the first layout as it is saved.
func (l Line) Default() []byte { return save(l.known) }

// Read returns all items of a saved layout. An item the layout does not know is
// added at the end, switched off; ok is false when this is no layout.
func (l Line) Read(data []byte) (items []Item, ok bool) {
	var saved []kept
	if json.Unmarshal(data, &saved) != nil || saved == nil {
		return nil, false
	}
	left := map[string]Item{}
	for _, item := range l.known {
		item.On = false
		left[item.ID] = item
	}
	for _, k := range saved {
		if item, is := left[k.ID]; is {
			item.On = k.On
			items = append(items, item)
			delete(left, k.ID)
		}
	}
	for _, item := range l.known {
		if item, is := left[item.ID]; is {
			items = append(items, item)
		}
	}
	for i := range items {
		items[i].Earlier, items[i].Later = i > 0, i < len(items)-1
	}
	return items, true
}

// Show returns the layout with one item turned on or off.
func (l Line) Show(data []byte, id string, on bool) (changed []byte, ok bool) {
	items, i := l.find(data, id)
	if i < 0 {
		return nil, false
	}
	items[i].On = on
	return save(items), true
}

// Move returns the layout with one item a place earlier or later. An item that
// is already at that end stays.
func (l Line) Move(data []byte, id string, earlier bool) (changed []byte, ok bool) {
	items, i := l.find(data, id)
	if i < 0 {
		return nil, false
	}
	to := i + 1
	if earlier {
		to = i - 1
	}
	if to >= 0 && to < len(items) {
		items[i], items[to] = items[to], items[i]
	}
	return save(items), true
}

// Shown returns the ids of the items that are on, in order.
func (l Line) Shown(data []byte) []string {
	ids := []string{}
	items, _ := l.Read(data)
	for _, item := range items {
		if item.On {
			ids = append(ids, item.ID)
		}
	}
	return ids
}

// Words says what the line shows.
func Words(items []Item) string {
	var names []string
	for _, item := range items {
		if item.On {
			names = append(names, item.Name)
		}
	}
	if names == nil {
		return "Nothing"
	}
	return strings.Join(names, ", ")
}

// find returns the items and the place of one of them, -1 when it is not there.
func (l Line) find(data []byte, id string) ([]Item, int) {
	items, _ := l.Read(data)
	for i, item := range items {
		if item.ID == id {
			return items, i
		}
	}
	return nil, -1
}

func save(items []Item) []byte {
	saved := make([]kept, len(items))
	for i, item := range items {
		saved[i] = kept{item.ID, item.On}
	}
	data, _ := json.Marshal(saved) // plain strings and booleans: cannot fail
	return data
}

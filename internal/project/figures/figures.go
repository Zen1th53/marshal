package figures

import (
	"encoding/json"
	"slices"
)

// List is what was measured of one thing, the oldest first.
type List struct {
	About string  `json:"about"`
	All   []int64 `json:"all"`
}

// Most is how many are kept. Older ones say little about how it is now.
const Most = 100

// Read reads a list; what is damaged counts as nothing.
func Read(data []byte) List {
	var l List
	if json.Unmarshal(data, &l) != nil {
		return List{}
	}
	return l
}

// With is the list with one more, as it is saved.
func (l List) With(about string, value int64) []byte {
	l.About, l.All = about, append(l.All, value)
	l.All = l.All[max(0, len(l.All)-Most):]
	data, _ := json.Marshal(l) // text and numbers always can be
	return data
}

// Middle is the one with as many smaller as larger ones: a single odd figure does
// not move it. Largest is the largest one.
func (l List) Middle() (middle, largest int64) {
	if len(l.All) == 0 {
		return 0, 0
	}
	sorted := slices.Sorted(slices.Values(l.All))
	return sorted[(len(sorted)-1)/2], sorted[len(sorted)-1]
}

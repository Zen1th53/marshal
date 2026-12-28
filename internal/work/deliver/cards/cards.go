package cards

import (
	"bytes"
	"encoding/json"
	"io"
	"slices"
	"strings"
)

// Name is the file name of a card.
const Name = "node.json"

type card struct {
	Address  string    `json:"address"`
	Does     string    `json:"does"`
	Children []string  `json:"children"`
	Imports  *[]string `json:"imports,omitempty"`
}

// Merge is the card with what both sides changed since base. It is false when both wrote something
// else in the same place, and when one of the three is not a card that can be written again whole.
func Merge(base, ours, theirs string) (string, bool) {
	var all [3]card
	for i, text := range []string{base, ours, theirs} {
		d := json.NewDecoder(strings.NewReader(text))
		d.DisallowUnknownFields()
		if d.Decode(&all[i]) != nil {
			return "", false
		}
		if _, err := d.Token(); err != io.EOF {
			return "", false
		}
	}
	was, mine, other := all[0], all[1], all[2]
	address, first := pick(was.Address, mine.Address, other.Address)
	does, second := pick(was.Does, mine.Does, other.Does)
	if !first || !second {
		return "", false
	}
	both := card{Address: address, Does: does, Children: list(was.Children, mine.Children, other.Children)}
	has := mine.Imports != nil
	if has == (was.Imports != nil) {
		has = other.Imports != nil // only the other side can have changed that
	}
	if has {
		imports := list(names(was.Imports), names(mine.Imports), names(other.Imports))
		both.Imports = &imports
	}
	var b bytes.Buffer
	e := json.NewEncoder(&b)
	e.SetEscapeHTML(false)
	e.SetIndent("", "  ")
	_ = e.Encode(both) // plain values only
	return b.String(), true
}

func pick(base, ours, theirs string) (string, bool) {
	if theirs == base || theirs == ours {
		return ours, true
	}
	return theirs, ours == base
}

func names(list *[]string) []string {
	if list == nil {
		return nil
	}
	return *list
}

// list is ours without what they took out, and with what they added at its end.
func list(base, ours, theirs []string) []string {
	both := []string{}
	for _, name := range ours {
		if slices.Contains(theirs, name) || !slices.Contains(base, name) {
			both = append(both, name)
		}
	}
	for _, name := range theirs {
		if !slices.Contains(base, name) && !slices.Contains(both, name) {
			both = append(both, name)
		}
	}
	return both
}

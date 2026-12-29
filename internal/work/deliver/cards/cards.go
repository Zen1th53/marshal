package cards

import (
	"bytes"
	"encoding/json"
	"io"
	"slices"
	"strings"
	"unicode/utf8"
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
		var ok bool
		if all[i], ok = read(text); !ok {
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
	return both.text(), true
}

// Naming is the card with these children named too. It is false when nothing is missing, and when it is
// not a card that can be written again whole.
func Naming(text string, children []string) (string, bool) {
	c, ok := read(text)
	if !ok || !plain(text) {
		return "", false
	}
	was := len(c.Children)
	c.Children = list(nil, c.Children, children)
	return c.text(), len(c.Children) > was
}

// Child reports whether a card can name a folder of this name.
func Child(name string) bool {
	return utf8.ValidString(name) && strings.TrimSpace(name) == name && !strings.ContainsAny(name, "\\:\r\n")
}

// plain reports whether a card has each of its fields once, spelled as they are here, and its list of
// children among them. The decoder takes also others, and writing such a card anew would hide that.
func plain(text string) bool {
	seen := map[string]bool{}
	d := json.NewDecoder(strings.NewReader(text))
	_, _ = d.Token() // the text has been read as a card, so this and what follows is there
	for d.More() {
		key, _ := d.Token()
		name, _ := key.(string)
		var value json.RawMessage
		if d.Decode(&value) != nil || seen[name] || !slices.Contains([]string{"address", "does", "children", "imports"}, name) ||
			string(value) == "null" && (name == "address" || name == "does") {
			return false
		}
		seen[name] = true
	}
	return seen["children"] && utf8.ValidString(text)
}

func (c card) text() string {
	var b bytes.Buffer
	e := json.NewEncoder(&b)
	e.SetEscapeHTML(false)
	e.SetIndent("", "  ")
	_ = e.Encode(c) // plain values only
	return b.String()
}

func read(text string) (c card, ok bool) {
	d := json.NewDecoder(strings.NewReader(text))
	d.DisallowUnknownFields()
	if d.Decode(&c) != nil {
		return card{}, false
	}
	_, err := d.Token()
	return c, err == io.EOF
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

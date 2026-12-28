package guard

import (
	"encoding/json"
	"io"
	"path"
	"slices"
	"strings"
)

const cardName = "node.json"

type card struct {
	address, does     string
	children, imports []string
	lists, bad        bool
}

func (c card) allows(name string) bool {
	return slices.ContainsFunc(c.imports, func(dep string) bool { return name == dep || strings.HasPrefix(name, dep+"/") })
}

func address(root, dir string) string {
	if dir == root {
		return ""
	}
	if root == "." {
		return dir
	}
	return strings.TrimPrefix(dir, root+"/")
}

// decode reads the fields one by one, so that a key given twice or a missing
// address cannot pass for a right card. wrong is "" for a card that can be read.
func decode(data string, implicitRoot bool) (c card, wrong string) {
	const unreadable = "cannot be read"
	d := json.NewDecoder(strings.NewReader(data))
	if first, err := d.Token(); err != nil || first != json.Delim('{') {
		return c, unreadable
	}
	seen := map[string]bool{}
	for d.More() {
		key, err := d.Token()
		name, ok := key.(string)
		if err != nil || !ok {
			return c, unreadable
		}
		if seen[name] {
			return c, "has " + name + " twice"
		}
		seen[name] = true
		switch name {
		case "address", "does":
			var v *string
			if d.Decode(&v) != nil || v == nil {
				return c, "needs a text as its " + name
			}
			if name == "address" {
				c.address = *v
			} else {
				c.does = *v
			}
		case "children", "imports":
			var list []string
			if d.Decode(&list) != nil {
				return c, "needs a list of names as its " + name
			}
			for i, item := range list {
				if !Valid(item) || item == "." || strings.TrimSpace(item) != item || slices.Contains(list[:i], item) {
					return c, "has a wrong or repeated name in its " + name
				}
			}
			if name == "children" {
				c.children = list
			} else {
				c.imports, c.lists = list, true
			}
		default:
			return c, "has the unknown field " + name
		}
	}
	if _, err := d.Token(); err != nil {
		return c, unreadable
	}
	if _, err := d.Token(); err != io.EOF {
		return c, unreadable
	}
	switch {
	case !seen["address"] && !implicitRoot:
		return c, "has no address"
	case !seen["children"]:
		return c, "does not name its children; an empty list is enough"
	case strings.TrimSpace(c.does) == "" || strings.ContainsAny(c.does, "\r\n"):
		return c, "does not say in one line what the folder does"
	}
	return c, ""
}

// cards reads the cards and reports what is wrong with them. A folder has to have
// one when a card stands above it; so the folders of an old project need none until
// a branch grows there.
func (s Snapshot) cards(root string, legacy map[string]bool, report func(Finding, string)) map[string]card {
	say := func(file, text string) { report(Finding{Kind: Card, File: file, Text: text}, text) }
	placement := func(file, text string) { report(Finding{Kind: Placement, File: file, Text: text}, text) }
	cards, dirs := map[string]card{}, map[string]bool{root: true}
	bad := map[string]bool{}
	_, whole := s.Files[path.Join(root, cardName)] // the root has a card: all is one tree
	for p, f := range s.Files {
		dir := path.Dir(p)
		switch {
		case f.Foreign:
		case !Valid(p):
			placement(p, "This name cannot be an address.")
		case !f.Mode.IsRegular():
			if whole || within(dir, root) && s.carded(root, dir) {
				placement(p, "This is a link. In a tree one way leads to a file: put the file itself here.")
			}
		case within(dir, root):
			for d := dir; !dirs[d]; d = path.Dir(d) {
				dirs[d] = true
			}
		case whole && f.Source && !within(root, dir):
			placement(p, "This code lies outside the tree. Its root is "+root+".")
		}
	}
	for dir := range dirs {
		file := path.Join(dir, cardName)
		f, ok := s.Files[file]
		if !ok || !f.Mode.IsRegular() {
			if !legacy[dir] && s.carded(root, dir) {
				say(file, "The folder "+Name(root, dir)+" has no card.")
			}
			continue
		}
		c, wrong := decode(f.Data, legacy != nil && dir == root)
		if want := address(root, dir); wrong == "" && c.address != want {
			wrong = "gives the address " + quoted(c.address) + " instead of " + quoted(want)
		}
		if wrong != "" {
			say(file, "The card of "+Name(root, dir)+" "+wrong+".")
			bad[dir] = true
			continue
		}
		cards[dir] = c
	}
	for dir, c := range cards {
		file := path.Join(dir, cardName)
		// A child grown before its parent had a card can still have an empty list.
		if at, _ := head(cards, root, dir); c.lists && at != dir && (legacy == nil || len(c.imports) > 0) {
			say(file, "Only the card at the top of a branch lists packages: that of "+Name(root, at)+".")
		}
		for _, name := range c.children {
			child := path.Join(dir, name)
			if strings.Contains(name, "/") || !dirs[child] {
				say(file, "The card of "+Name(root, dir)+" names "+name+", which is no folder in it.")
			} else if _, ok := s.Files[path.Join(child, cardName)]; legacy[child] && !ok {
				say(path.Join(child, cardName), "The folder "+Name(root, child)+" has no card.")
			}
		}
	}
	for dir := range dirs {
		if dir == root {
			continue
		}
		parent := path.Dir(dir)
		if _, present := s.Files[path.Join(dir, cardName)]; legacy[dir] && !present {
			continue
		}
		if c, ok := cards[parent]; ok && !slices.Contains(c.children, path.Base(dir)) {
			say(path.Join(parent, cardName), "The card of "+Name(root, parent)+" does not name its child "+path.Base(dir)+".")
		}
	}
	for dir := range bad {
		cards[dir] = card{bad: true} // so that nothing below it passes for a branch of its own
	}
	return cards
}

// carded tells whether a card stands above a folder.
func (s Snapshot) carded(root, dir string) bool {
	for d := dir; d != root && d != "."; {
		d = path.Dir(d)
		if _, ok := s.Files[path.Join(d, cardName)]; ok {
			return true
		}
	}
	return false
}

func quoted(s string) string { return `"` + s + `"` }

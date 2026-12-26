package guard

import (
	"encoding/json"
	"io"
	"path"
	"slices"
	"strings"
)

type card struct {
	address, does     string
	children, imports []string
}

func (c card) allows(name string) bool {
	for _, dep := range c.imports {
		if name == dep || strings.HasPrefix(name, dep+"/") {
			return true
		}
	}
	return false
}

func address(root, dir string) string {
	if dir == root {
		return ""
	}
	return strings.TrimPrefix(dir, root+"/")
}

// Decode fields individually so duplicate keys and a missing root address
// cannot be mistaken for a valid card.
func decode(data, want string) (card, bool) {
	var c card
	d := json.NewDecoder(strings.NewReader(data))
	first, err := d.Token()
	if err != nil || first != json.Delim('{') {
		return c, false
	}
	seen := map[string]bool{}
	for d.More() {
		key, err := d.Token()
		name, ok := key.(string)
		if err != nil || !ok || seen[name] {
			return c, false
		}
		seen[name] = true
		switch name {
		case "address", "does":
			var v *string
			if d.Decode(&v) != nil || v == nil {
				return c, false
			}
			if name == "address" {
				c.address = *v
			} else {
				c.does = *v
			}
		case "children", "imports":
			var list []string
			if d.Decode(&list) != nil || list == nil {
				return c, false
			}
			unique := map[string]bool{}
			for _, item := range list {
				if !Valid(item) || item == "." || unique[item] || strings.TrimSpace(item) != item {
					return c, false
				}
				unique[item] = true
			}
			if name == "children" {
				c.children = list
			} else {
				c.imports = list
			}
		default:
			return c, false
		}
	}
	if _, err := d.Token(); err != nil {
		return c, false
	}
	_, err = d.Token()
	head := want != "" && !strings.Contains(want, "/")
	return c, err == io.EOF && seen["address"] && c.address == want && strings.TrimSpace(c.does) != "" && !strings.ContainsAny(c.does, "\r\n") && seen["children"] && (head || !seen["imports"])
}

func (s Snapshot) cards(root string, report func(Finding, string)) map[string]card {
	cards := map[string]card{}
	dirs := map[string]bool{}
	for p, f := range s.Files {
		if !Valid(p) || p == "." {
			report(Finding{File: p, Problem: "Invalid project path."}, "")
			continue
		}
		if !f.Mode.IsRegular() {
			report(Finding{File: p, Problem: "A link or special file has no unique tree path."}, f.Data)
			continue
		}
		dir := path.Dir(p)
		if !within(dir, root) {
			if f.Source || path.Base(p) == "node.json" {
				report(Finding{File: p, Problem: "File is outside the tree root."}, "")
			}
			continue
		}
		for d := dir; !dirs[d]; d = path.Dir(d) {
			dirs[d] = true
			if d == root {
				break
			}
		}
	}
	dirs[root] = true
	for dir := range dirs {
		p := path.Join(dir, "node.json")
		f, ok := s.Files[p]
		if !ok {
			report(Finding{File: p, Problem: "Missing node card."}, "")
			continue
		}
		c, valid := decode(f.Data, address(root, dir))
		if !valid || !f.Mode.IsRegular() {
			report(Finding{File: p, Problem: "Invalid node card or address."}, f.Data)
			continue
		}
		cards[dir] = c
		for _, name := range c.children {
			if strings.Contains(name, "/") || !dirs[path.Join(dir, name)] {
				report(Finding{File: p, Problem: "Card lists a missing or indirect child."}, name)
			}
		}
	}
	for dir := range dirs {
		if dir == root {
			continue
		}
		parent := path.Dir(dir)
		if c, ok := cards[parent]; ok && !slices.Contains(c.children, path.Base(dir)) {
			report(Finding{File: path.Join(parent, "node.json"), Problem: "Card omits child " + path.Base(dir) + "."}, dir)
		}
	}
	for p, f := range s.Files {
		if _, ok := cards[path.Dir(p)]; f.Source && !ok && within(p, root) {
			report(Finding{File: p, Problem: "Source has no owning card."}, "")
		}
	}
	return cards
}

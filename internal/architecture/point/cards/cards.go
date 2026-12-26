package cards

import (
	"encoding/json"
	"path"
	"slices"
	"strings"
)

// Part has its own files, without those of the parts in it.
type Part struct {
	ID, Name, Parent, Does string
	Files                  []string
}

// Card is a part with its place in the tree. Folder is where its code lies in the
// project, Address the way there from the root. Without a node.json both come from
// the files: the deepest folder that has them all.
type Card struct {
	Part
	Address, Folder string
	Children        []string // ids, in the order of the card
	File            string   // its node.json, or ""
}

// Read matches the parts of a map with the cards in the project. root is the folder
// in which the tree begins, "." for the project itself.
func Read(parts []Part, root string, read func(string) ([]byte, error)) map[string]*Card {
	cards := map[string]*Card{}
	children := map[string][]string{}
	order := map[string][]string{}
	for _, p := range parts {
		c := &Card{Part: p}
		cards[p.ID] = c
		children[p.Parent] = append(children[p.Parent], p.ID)
		for _, file := range p.Files {
			if path.Base(file) != "node.json" {
				continue
			}
			data, err := read(file)
			var disk struct {
				Address  *string
				Does     string
				Children []string
			}
			if err == nil && json.Unmarshal(data, &disk) == nil && disk.Address != nil {
				c.Address, c.Does, c.File, c.Folder = *disk.Address, disk.Does, file, path.Dir(file)
				order[p.ID] = disk.Children
				break
			}
		}
	}
	for _, p := range parts {
		c := cards[p.ID]
		if c.File == "" {
			c.Folder = common(cards, children, p.ID, "")
			c.Address = address(root, c.Folder)
		}
		c.Children = slices.Clone(children[p.ID])
		rank := func(id string) int {
			if i := slices.Index(order[p.ID], path.Base(cards[id].Folder)); i >= 0 {
				return i
			}
			return len(order[p.ID])
		}
		for _, id := range c.Children { // the rank asks for the folder of each child
			if x := cards[id]; x.File == "" {
				x.Folder = common(cards, children, id, "")
			}
		}
		slices.SortStableFunc(c.Children, func(a, b string) int { return rank(a) - rank(b) })
	}
	return cards
}

// address is "" for the root and for what lies above it. A folder beside the root
// keeps its whole path.
func address(root, folder string) string {
	if root == "." && folder != "." {
		return folder
	}
	if folder == "." || folder == root || strings.HasPrefix(root, folder+"/") {
		return ""
	}
	return strings.TrimPrefix(folder, root+"/")
}

// common is the deepest folder that has all files of a part and of the parts in it.
func common(cards map[string]*Card, children map[string][]string, id, until string) string {
	for _, file := range cards[id].Files {
		dir := path.Dir(file)
		if until == "" {
			until = dir
		}
		for until != "." && until != dir && !strings.HasPrefix(dir, until+"/") {
			until = path.Dir(until)
		}
	}
	for _, child := range children[id] {
		until = common(cards, children, child, until)
	}
	if until == "" {
		return "."
	}
	return until
}

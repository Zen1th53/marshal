package cards

import (
	"encoding/json"
	"path"
)

// Part has its own files, without those of the parts in it.
type Part struct {
	ID, Name, Parent, Does string
	Files                  []string
}

// Card ties a map identity to the address written in its own folder.
type Card struct {
	Part
	Address  string
	Children []string
	File     string
}

// Read uses the map hierarchy for drawings without node files.
func Read(parts []Part, read func(string) ([]byte, error)) map[string]*Card {
	cards := map[string]*Card{}
	for _, p := range parts {
		c := &Card{Part: p}
		cards[p.ID] = c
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
				c.Address, c.Does, c.Children, c.File = *disk.Address, disk.Does, disk.Children, file
				break
			}
		}
	}
	for _, p := range parts {
		c := cards[p.ID]
		if c.File == "" {
			c.Address = c.ID
			for id := c.Parent; id != ""; id = cards[id].Parent {
				parent := cards[id]
				if parent.File != "" {
					c.Address = path.Join(parent.Address, c.Address)
					break
				}
				c.Address = path.Join(id, c.Address)
			}
		}
	}
	children := map[string][]Part{}
	for _, p := range parts {
		children[p.Parent] = append(children[p.Parent], p)
	}
	for _, c := range cards {
		order := c.Children
		c.Children = nil
		byName := map[string]string{}
		for _, p := range children[c.ID] {
			byName[path.Base(cards[p.ID].Address)] = p.ID
		}
		for _, name := range order {
			if id := byName[name]; id != "" {
				c.Children = append(c.Children, id)
				delete(byName, name)
			}
		}
		for _, p := range children[c.ID] {
			if byName[path.Base(cards[p.ID].Address)] == p.ID {
				c.Children = append(c.Children, p.ID)
			}
		}
	}
	return cards
}

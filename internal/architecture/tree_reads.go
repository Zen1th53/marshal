package architecture

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path"
	"strings"

	"github.com/Zen1th53/marshal/internal/architecture/files"
	"github.com/Zen1th53/marshal/internal/architecture/lookup"
	"github.com/Zen1th53/marshal/internal/architecture/point"
)

func (p *Project) treeTools() []lookup.Tool {
	ref := lookup.Argument{Name: "reference", About: "JSON text of the Reference returned by the first lookup. Repeat it on every page."}
	id := lookup.Argument{Name: "id", About: "Selected part ID", Needed: true}
	selected := id
	selected.Needed = false
	feature := lookup.Argument{Name: "feature", About: "Words describing the feature"}
	required := feature
	required.Needed = true
	tools := []lookup.Tool{
		{Name: "tree_find", About: "Find a part by selection, project path or feature. Offer the user the Choices by name when tied.", Arguments: []lookup.Argument{ref, selected, {Name: "place", About: "Part or line ID, address or file path"}, feature}},
		{Name: "tree_card", About: "Read a node, its family, files, ranges and links.", Arguments: []lookup.Argument{ref, id}},
		{Name: "tree_branch", About: "Read descendants in card order. Use Next as the next offset.", Arguments: []lookup.Argument{ref, id, {Name: "offset", Number: true, About: "Descendants already read"}, {Name: "max_records", Number: true, About: "Page size, at most 200"}}},
		{Name: "tree_grow", About: "Suggest a father and a free child address without reserving it. Ask the user about ties.", Arguments: []lookup.Argument{ref, required, selected}},
	}
	for i, t := range tools {
		tools[i].Run = func(ctx context.Context, c lookup.Call) (string, error) { return p.treeRead(ctx, t.Name, c) }
	}
	return tools
}

type treeView struct {
	drawing Map
	cards   map[string]*point.Card
}

func (p *Project) view() (treeView, error) {
	m, err := p.Map()
	if err != nil {
		return treeView{}, err
	}
	cards := pointMap(m).Cards(func(file string) ([]byte, error) { return files.Read(p.folder, file) })
	return treeView{m, cards}, nil
}

// FindPlace starts a search on the newest drawing, including drafts.
func (p *Project) FindPlace(ctx context.Context, query, base string) (Found, error) {
	v, err := p.view()
	if err != nil {
		return Found{}, err
	}
	return p.findPlace(ctx, v, query, base, nil)
}

func (p *Project) findPlace(ctx context.Context, v treeView, query, base string, ref *Reference) (Found, error) {
	m := v.drawing
	selection := Selection{Revision: m.Revision, Digest: m.Digest}
	var found []point.Match
	if query == "" && ref != nil {
		ids, err := point.Scope(pointMap(m), point.Selection(ref.Selection))
		if err != nil {
			return Found{}, ErrPlaceChanged
		}
		for _, id := range ids {
			found = append(found, point.Match{ID: id, Evidence: "selected place"})
		}
	} else if strings.TrimSpace(query) == "" {
		return Found{}, errors.New("Choose a place or describe a feature.")
	} else {
		found = point.Exact(pointMap(m), v.cards, query)
		if len(found) == 0 {
			for _, l := range m.Lines {
				if l.ID == query {
					selection.Kind, selection.ID = "line", l.ID
					found = []point.Match{{ID: l.From, Evidence: l.Label}, {ID: l.To, Evidence: l.Label}}
					break
				}
			}
		}
		if len(found) == 0 {
			for _, area := range m.Areas {
				if area.ID == query {
					selection.Kind, selection.ID, selection.Parts = "area", area.ID, area.Parts
					for _, id := range area.Parts {
						found = append(found, point.Match{ID: id, Evidence: area.Name})
					}
					break
				}
			}
		}
	}
	ranked := len(found) == 0
	if ranked {
		evidence, err := p.evidence(ctx, m, ref)
		if err != nil {
			return Found{}, err
		}
		found = point.Find(pointMap(m), v.cards, query, evidence)
	}
	var out Found
	tied := point.Tied(found)
	var ids []string
	for i, x := range found {
		card := v.cards[x.ID]
		out.Matches = append(out.Matches, Candidate{x.ID, card.Name, card.Address, x.Evidence})
		if i < tied {
			ids = append(ids, x.ID)
			if tied > 1 && ranked {
				out.Choices = append(out.Choices, Choice{ID: x.ID, Label: card.Name})
			}
		}
	}
	if ref != nil {
		out.Reference = *ref
		return out, nil
	}
	if selection.Kind == "" {
		if len(ids) == 1 {
			selection.Kind, selection.ID = "part", ids[0]
		} else {
			selection.Kind, selection.Parts = "area", ids
			if len(ids) == 0 {
				for _, part := range m.Parts {
					if part.Parent == "" {
						selection.Parts = append(selection.Parts, part.ID)
					}
				}
			}
		}
	}
	var err error
	out.Reference, _, err = p.reference(ctx, m, selection, p.folder, base)
	return out, err
}

func (p *Project) evidence(ctx context.Context, m Map, ref *Reference) (map[string][]string, error) {
	functions, err := p.Functions()
	if err != nil {
		return nil, err
	}
	out := map[string][]string{}
	owner := map[string]string{}
	for _, part := range m.Parts {
		for _, file := range part.Files {
			owner[file] = part.ID
		}
		for _, f := range functions[part.ID] {
			out[part.ID] = append(out[part.ID], f.Title)
		}
	}
	var hashes map[string]string
	if ref != nil {
		hashes = ref.Hashes
	}
	symbols, err := p.index.Symbols(ctx, hashes)
	if err != nil {
		return nil, err
	}
	for _, s := range symbols {
		id := owner[s.File]
		out[id] = append(out[id], fmt.Sprintf("%s %s %s:%d-%d", s.Kind, s.Name, s.File, s.From, s.To))
	}
	return out, nil
}

func (p *Project) treeRead(ctx context.Context, tool string, c lookup.Call) (string, error) {
	ref := p.bound
	if raw := c.Text("reference"); raw != "" {
		var r Reference
		if json.Unmarshal([]byte(raw), &r) != nil || ref != nil && fingerprint(r) != fingerprint(ref) {
			return "", ErrPlaceChanged
		}
		ref = &r
	}
	if ref != nil {
		if err := p.CheckPlace(ctx, *ref, p.folder, ref.Base); err != nil {
			return "", err
		}
	} else if c.Number("offset") > 0 {
		return "", ErrPlaceChanged
	}
	v, err := p.view()
	if err != nil {
		return "", err
	}
	id := c.Text("id")
	if id != "" && v.cards[id] == nil {
		return "", ErrPlaceChanged
	}
	query := id
	if query == "" {
		query = c.Text("place")
	}
	if query == "" && ref != nil && ref.Kind == "part" {
		query = ref.ID
	}
	if query == "" && (ref == nil || tool == "tree_grow") {
		query = c.Text("feature")
	}
	found, err := p.findPlace(ctx, v, query, "", ref)
	if err != nil {
		return "", err
	}
	result := map[string]any{"Reference": found.Reference}
	switch tool {
	case "tree_find":
		result["Matches"], result["Choices"] = found.Matches, found.Choices
	case "tree_card":
		card := v.cards[id]
		result["Card"] = card
		var incoming, outgoing []Line
		for _, l := range v.drawing.Lines {
			if l.To == id {
				incoming = append(incoming, l)
			}
			if l.From == id {
				outgoing = append(outgoing, l)
			}
		}
		result["Incoming"], result["Outgoing"] = incoming, outgoing
		var ranges []string
		for _, file := range card.Files {
			n, ok := p.lineCount(file)
			if !ok {
				return "", ErrPlaceChanged
			}
			ranges = append(ranges, fmt.Sprintf("%s:%d-%d", file, min(1, n), n))
		}
		result["Ranges"] = ranges
	case "tree_branch":
		v.branch(id, c, result)
	case "tree_grow":
		if len(found.Choices) > 0 {
			result["Choices"] = found.Choices
			break
		}
		if err := v.grow(p.folder, c.Text("feature"), found.Matches, result); err != nil {
			return "", err
		}
	}
	if err := p.CheckPlace(ctx, found.Reference, p.folder, found.Reference.Base); err != nil {
		return "", err
	}
	data, err := json.Marshal(result)
	return string(data), err
}

func (v treeView) taken(root *os.Root, dir, address, name string) (bool, error) {
	for _, card := range v.cards {
		if card.Address == path.Join(address, name) {
			return true, nil
		}
	}
	_, err := root.Lstat(path.Join(dir, name))
	if errors.Is(err, os.ErrNotExist) {
		return false, nil
	}
	return true, err
}

func (v treeView) branch(id string, c lookup.Call, result map[string]any) {
	type descendant struct{ ID, Address, Does string }
	descendants := []descendant{}
	var walk func(string)
	walk = func(parent string) {
		for _, child := range v.cards[parent].Children {
			x := v.cards[child]
			descendants = append(descendants, descendant{x.ID, x.Address, x.Does})
			walk(child)
		}
	}
	walk(id)
	offset, limit := min(len(descendants), c.Number("offset")), min(200, c.Number("max_records"))
	if limit == 0 {
		limit = 20
	}
	end := min(len(descendants), offset+limit)
	result["Descendants"] = descendants[offset:end]
	if end < len(descendants) {
		result["Next"] = end
	}
}

func (v treeView) grow(folder, feature string, matches []Candidate, result map[string]any) error {
	father, why := "", "No branch matches. Grow from the root."
	if len(matches) > 0 {
		father, why = matches[0].ID, matches[0].Evidence
	}
	address, dir := "", ""
	for _, card := range v.cards {
		if card.ID == father || father == "" && card.Address == "" {
			father, address = card.ID, card.Address
			if card.File != "" {
				dir = path.Dir(card.File)
			} else {
				dir = address
			}
			break
		}
	}
	name := point.ChildName(feature)
	child := name
	root, err := os.OpenRoot(folder)
	if err != nil {
		return err
	}
	defer root.Close()
	for i := 2; ; i++ {
		taken, err := v.taken(root, dir, address, child)
		if err != nil {
			return err
		}
		if !taken {
			break
		}
		child = fmt.Sprintf("%s-%d", name, i)
	}
	result["Father"], result["Address"], result["Why"] = father, path.Join(address, child), why
	return nil
}

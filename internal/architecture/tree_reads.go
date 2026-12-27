package architecture

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"

	"github.com/Zen1th53/marshal/internal/architecture/files"
	"github.com/Zen1th53/marshal/internal/architecture/lookup"
	"github.com/Zen1th53/marshal/internal/architecture/point"
	"github.com/Zen1th53/marshal/internal/architecture/tree"
)

func (p *Project) treeTools() []lookup.Tool {
	ref := lookup.Argument{Name: "reference", About: "The Reference of an earlier answer or of the task, so that the next page is read from the same map"}
	id := lookup.Argument{Name: "id", About: "The ID of a part"}
	needed := id
	needed.Needed = true
	feature := lookup.Argument{Name: "feature", About: "What is wanted, in a few words"}
	wanted := feature
	wanted.Needed = true
	tools := []lookup.Tool{
		{Name: "tree_find", About: "Find the branch in which something lives, by the user's selection, a path, an address or words. When there are Choices, let the user choose one of them by its label.",
			Arguments: []lookup.Argument{ref, id, {Name: "place", About: "The ID of a part or a line, an address or a file"}, feature}},
		{Name: "tree_card", About: "Read one branch: its address, job, father, children, files with their lines, and links.", Arguments: []lookup.Argument{ref, needed}},
		{Name: "tree_branch", About: "Read what lies below a branch, in the order of the cards. Next is the offset of the next page.",
			Arguments: []lookup.Argument{ref, needed, {Name: "offset", Number: true, About: "Where the page begins"}, {Name: "max_records", Number: true, About: "Branches on a page, at most 200"}}},
		{Name: "tree_grow", About: "Find the father that fits a new feature best, and a free address below it. Nothing is made or reserved. When there are Choices, let the user choose.",
			Arguments: []lookup.Argument{ref, wanted, id}},
	}
	for i, t := range tools {
		tools[i].Run = func(ctx context.Context, c lookup.Call) (string, error) { return p.treeRead(ctx, t.Name, c) }
	}
	return tools
}

// treeView is one map with the cards of its parts.
type treeView struct {
	drawing Map
	cards   map[string]*point.Card
}

// view is that of a place, or the newest one.
func (p *Project) view(of *place) (treeView, error) {
	var m Map
	var err error
	if of != nil {
		if m, err = p.MapAt(of.Revision); err != nil || m.Digest != of.Digest {
			return treeView{}, ErrPlaceChanged
		}
	} else if m, err = p.Map(); err != nil {
		return treeView{}, err
	}
	cards, err := p.cardsIn(m, p.folder)
	return treeView{m, cards}, err
}

// FindPlace searches the newest map for a path, an address or a feature in words.
func (p *Project) FindPlace(ctx context.Context, query string) (Found, error) {
	v, err := p.view(nil)
	if err != nil {
		return Found{}, err
	}
	return p.find(ctx, v, query, nil)
}

func (p *Project) find(ctx context.Context, v treeView, query string, of *place) (Found, error) {
	m := pointMap(v.drawing)
	var found []point.Match
	ranked := false
	switch {
	case strings.TrimSpace(query) != "":
		if found = point.Exact(m, v.cards, query); len(found) > 0 {
			break
		}
		if i := slices.IndexFunc(m.Lines, func(l point.Line) bool { return l.ID == query }); i >= 0 {
			found = []point.Match{{ID: m.Lines[i].From, Evidence: m.Lines[i].Label}, {ID: m.Lines[i].To, Evidence: m.Lines[i].Label}}
			break
		}
		evidence, err := p.evidence(ctx, v.drawing)
		if err != nil {
			return Found{}, err
		}
		ranked, found = true, point.Find(m, v.cards, query, evidence, sourceLanguages)
	case of != nil && of.Kind == kindBranch:
		if found = point.Exact(m, v.cards, of.ID); len(found) == 0 {
			return Found{}, ErrPlaceChanged
		}
	case of != nil:
		ids, err := point.Scope(m, point.Selection(of.Selection))
		if err != nil {
			return Found{}, ErrPlaceChanged
		}
		for _, id := range ids {
			found = append(found, point.Match{ID: id, Evidence: "selected by the user"})
		}
	default:
		return Found{}, errors.New("a place or a few words are needed")
	}
	var out Found
	tied := point.Tied(found)
	names := map[string]int{}
	for i, x := range found {
		card := v.cards[x.ID]
		out.Matches = append(out.Matches, Candidate{x.ID, card.Name, card.Address, x.Evidence})
		if ranked && tied > 1 && i < tied {
			names[card.Name]++
			out.Choices = append(out.Choices, Choice{ID: x.ID, Label: card.Name})
		}
	}
	for i, c := range out.Choices { // two buttons never say the same
		if names[c.Label] > 1 {
			out.Choices[i].Label = c.Label + " (" + v.cards[c.ID].Address + ")"
		}
	}
	return out, nil
}

// evidence is what the code says about each part: its functions and its names.
func (p *Project) evidence(ctx context.Context, m Map) (map[string][]point.Signal, error) {
	functions, err := p.Functions()
	if err != nil {
		return nil, err
	}
	out, owner := map[string][]point.Signal{}, map[string]string{}
	for _, part := range m.Parts {
		for _, file := range part.Files {
			owner[file] = part.ID
		}
		for _, f := range functions[part.ID] {
			out[part.ID] = append(out[part.ID], point.Signal{Name: f.Title, Evidence: f.Title, Why: "This part includes " + f.Title + "."})
		}
	}
	symbols, err := p.index.Symbols(ctx)
	if err != nil {
		return nil, err
	}
	for _, s := range symbols {
		if id := owner[s.File]; id != "" {
			out[id] = append(out[id], point.Signal{Name: s.Name, Evidence: fmt.Sprintf("%s %s %s:%d-%d", s.Kind, s.Name, s.File, s.From, s.To), Why: s.File + " defines " + s.Name + "."})
		}
	}
	return out, nil
}

func (p *Project) treeRead(ctx context.Context, tool string, c lookup.Call) (string, error) {
	of := p.bound
	if key := c.Text("reference"); key != "" {
		x, err := p.place(key)
		if err != nil {
			return "", err
		}
		if of != nil && fingerprint(*of) != key {
			return "", ErrPlaceChanged
		}
		if of == nil {
			if err := p.CheckPlace(ctx, key); err != nil {
				return "", err
			}
			of = &x
		}
	}
	if of == nil && c.Number("offset") > 0 {
		return "", errors.New("the next page needs the Reference of the first one")
	}
	v, err := p.view(of)
	if err != nil {
		return "", err
	}
	id := c.Text("id")
	if id != "" && v.cards[id] == nil {
		return "", ErrPlaceChanged
	}
	result := map[string]any{}
	switch tool {
	case "tree_find":
		query := id
		if query == "" {
			query = c.Text("place")
		}
		if query == "" && of == nil {
			query = c.Text("feature")
		}
		found, err := p.find(ctx, v, query, of)
		if err != nil {
			return "", err
		}
		result["Matches"], result["Choices"] = found.Matches, found.Choices
		if len(found.Choices) == 0 && len(found.Matches) > 0 {
			id = found.Matches[0].ID
		}
	case "tree_card":
		if err := p.card(v, id, result); err != nil {
			return "", err
		}
	case "tree_branch":
		v.branch(id, c, result)
	case "tree_grow":
		s, err := p.suggest(ctx, v, c.Text("feature"), id, of)
		if err != nil {
			return "", err
		}
		result["Address"], result["Father"], result["FatherID"], result["Why"], result["Choices"] = s.Address, s.Father, s.fatherID, s.Why, s.Choices
	}
	if of != nil {
		result["Reference"] = fingerprint(*of)
	} else if id != "" && tool != "tree_grow" {
		address := v.cards[id].Address
		if address == "" {
			address = "."
		}
		// A part without a folder of its own has no reference; the user can still point at it.
		if _, key, err := p.branchPlace(v.drawing, address); err == nil {
			result["Reference"] = key
		} else if !errors.Is(err, ErrPlaceChanged) {
			return "", err
		}
	}
	data, err := json.Marshal(result)
	return string(data), err
}

func (p *Project) card(v treeView, id string, result map[string]any) error {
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
		if n, ok := p.lineCount(file); ok {
			ranges = append(ranges, fmt.Sprintf("%s:%d-%d", file, min(1, n), n))
		} else {
			ranges = append(ranges, file+" (no longer there)")
		}
	}
	result["Ranges"] = ranges
	return nil
}

func (v treeView) branch(id string, c lookup.Call, result map[string]any) {
	type descendant struct{ ID, Address, Does string }
	all := []descendant{}
	var walk func(string)
	walk = func(parent string) {
		for _, child := range v.cards[parent].Children {
			x := v.cards[child]
			all = append(all, descendant{x.ID, x.Address, x.Does})
			walk(child)
		}
	}
	walk(id)
	offset, limit := min(len(all), c.Number("offset")), min(200, c.Number("max_records"))
	if limit == 0 {
		limit = 20
	}
	end := min(len(all), offset+limit)
	result["Descendants"] = all[offset:end]
	if end < len(all) {
		result["Next"] = end
	}
}

// TreeSuggestion is where a feature would grow. With Choices the user has to click a
// father first; its ID is then the part for SuggestBranch.
type TreeSuggestion struct {
	Address, Father string // the free address; the father's name on the map, "the root" for the root
	Why             string
	Question        string // what the card asks
	Yes, No         string // its two buttons; beside Choices only No
	Choices         []Choice
	fatherID        string
}

const (
	mostChoices = 3
	notNow      = "Not now"
)

// SuggestBranch finds the best father for a feature. part is the one that the user
// chose, or "". Nothing is made; "Grow this branch" is GrowBranch with the address and
// the feature.
func (p *Project) SuggestBranch(ctx context.Context, feature, part string) (TreeSuggestion, error) {
	v, err := p.view(nil)
	if err != nil {
		return TreeSuggestion{}, err
	}
	if part != "" && v.cards[part] == nil {
		return TreeSuggestion{}, ErrPlaceChanged
	}
	return p.suggest(ctx, v, feature, part, nil)
}

func (p *Project) suggest(ctx context.Context, v treeView, feature, part string, of *place) (TreeSuggestion, error) {
	root, err := p.treeRoot()
	if err != nil {
		return TreeSuggestion{}, err
	}
	why := "You chose this part."
	if part == "" && of != nil {
		// What the user or the task points at is the father when it is one part.
		if of.Kind == "part" {
			part = of.ID
		} else if of.Kind == kindBranch {
			if at := point.Exact(pointMap(v.drawing), v.cards, of.ID); len(at) > 0 {
				part, why = at[0].ID, "This task belongs to this branch."
			}
		}
	}
	if part == "" {
		if strings.TrimSpace(feature) == "" {
			return TreeSuggestion{}, errors.New("a place or a few words are needed")
		}
		evidence, err := p.evidence(ctx, v.drawing)
		if err != nil {
			return TreeSuggestion{}, err
		}
		// A feature may also be a part ID. Only a click selects that part.
		matches := point.Find(pointMap(v.drawing), v.cards, feature, evidence, sourceLanguages)
		if len(matches) > mostChoices { // not all can be offered, so equal ones are told apart by their code
			if err := p.byCode(ctx, v.drawing, matches, feature); err != nil {
				return TreeSuggestion{}, err
			}
		}
		why = "No branch fits, so it is a new one at the root."
		bestWords := 0
		var choices []Choice
		seen := map[string]bool{}
		for _, match := range matches {
			card := v.cards[match.ID]
			folder := card.Folder
			if seen[folder] || root != "." && folder != root && !strings.HasPrefix(folder, root+"/") {
				continue
			}
			seen[folder] = true
			if len(choices) == 0 {
				part, why = match.ID, match.Why
				bestWords = match.Words
			} else if match.Words+1 < bestWords {
				continue
			}
			choices = append(choices, Choice{ID: match.ID, Label: card.Name + " (" + folder + ")"})
			if len(choices) == mostChoices {
				break
			}
		}
		if len(choices) > 1 {
			return TreeSuggestion{Question: "Where does this belong? I suggest " + choices[0].Label + ".", No: notNow, Choices: choices, Why: why}, nil
		}
	}
	s := TreeSuggestion{Father: "the root", Why: why, Yes: "Grow this branch", No: notNow}
	folder := root
	if c := v.cards[part]; c != nil {
		s.fatherID = part
		if addressOf(root, c.Folder) != "." && (root == "." || strings.HasPrefix(c.Folder, root+"/")) {
			folder, s.Father = c.Folder, c.Name
		}
	}
	name := point.ChildName(feature)
	if !tree.NameFits(name) {
		name += "_branch" // a word that a language keeps for itself
	}
	child := name
	for i := 2; ; i++ {
		_, err := os.Lstat(filepath.Join(p.folder, filepath.FromSlash(path.Join(folder, child))))
		if err != nil && !errors.Is(err, fs.ErrNotExist) {
			return TreeSuggestion{}, err
		}
		if err != nil && !v.has(path.Join(folder, child)) {
			break
		}
		child = fmt.Sprintf("%s_%d", name, i)
	}
	s.Address = addressOf(root, path.Join(folder, child))
	s.Question = fmt.Sprintf("Grow %s under %s?", s.Address, s.Father)
	return s, nil
}

// byCode puts equal matches in order: first the part whose code has more of the words
// of the feature.
func (p *Project) byCode(ctx context.Context, m Map, matches []point.Match, feature string) error {
	in := map[string]string{} // a file with code to its part
	var paths []string
	for _, x := range m.Parts {
		if !slices.ContainsFunc(matches, func(match point.Match) bool { return match.ID == x.ID }) {
			continue
		}
		for _, f := range x.Files {
			if files.Source(f) {
				in[f] = x.ID
				paths = append(paths, f)
			}
		}
	}
	said := point.NewSaid(feature)
	if err := files.Reader(p.folder)(ctx, paths, func(file string, data []byte, _ string) {
		said.Read(in[file], string(data))
	}); err != nil {
		return err
	}
	said.Order(matches)
	return nil
}

func (v treeView) has(folder string) bool {
	for _, c := range v.cards {
		if c.File != "" && c.Folder == folder {
			return true
		}
	}
	return false
}

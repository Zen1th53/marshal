package architecture

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"maps"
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

// FindPlace searches the newest map for a path, an address or a feature in words. It finds
// nothing when the words ask for a new branch and say where: SuggestBranch then has its address.
func (p *Project) FindPlace(ctx context.Context, query string) (Found, error) {
	v, err := p.view(nil)
	if err != nil {
		return Found{}, err
	}
	if _, asked, err := p.toMake(v, query); err != nil || asked {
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
		at, asked, err := p.toMake(v, query)
		if err != nil || asked && at.name != "" {
			return Found{}, err // nothing that is there is meant
		}
		var id string
		if id, err = p.partOfNamedFile(v, query); err != nil {
			return Found{}, err
		} else if id != "" {
			found = []point.Match{{ID: id, Evidence: "a file that you named"}}
			break
		}
		if found, err = p.fitting(ctx, v, query, false); err != nil {
			return Found{}, err
		}
		ranked = true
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
	if ranked && len(found) > 0 && found[0].Said { // the code alone is no reason to choose for the user
		tied = min(len(found), mostChoices)
	}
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
		at, asked, err := p.toMake(v, feature)
		if err != nil {
			return TreeSuggestion{}, err
		}
		if asked {
			return p.under(v, root, at, feature, "You named this place.")
		}
		// A feature may also be a part ID. Only a click selects that part.
		matches, err := p.fitting(ctx, v, feature, true)
		if err != nil {
			return TreeSuggestion{}, err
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
	return p.under(v, root, wanted{part: part, folder: root}, feature, why)
}

// wanted is a branch that is to be made: its name, or "", and where. part is the father on the
// map, or "" when it has none; then folder is his.
type wanted struct{ part, folder, name string }

// under suggests a new branch at a place.
func (p *Project) under(v treeView, root string, at wanted, feature, why string) (TreeSuggestion, error) {
	s := TreeSuggestion{Father: "the root", Why: why, Yes: "Grow this branch", No: notNow}
	folder := at.folder
	if folder != root {
		s.Father = path.Base(folder)
	}
	if c := v.cards[at.part]; c != nil {
		s.fatherID = at.part
		if addressOf(root, c.Folder) != "." && (root == "." || strings.HasPrefix(c.Folder, root+"/")) {
			folder, s.Father = c.Folder, c.Name
		}
	}
	name := at.name
	if name == "" {
		name = point.ChildName(tree.Sentence(feature), path.Base(folder), sourceLanguages)
	}
	if !tree.NameFits(strings.ReplaceAll(name, "-", "_")) {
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

// toMake is the new branch that a feature asks for in so many words: "a new folder currencies
// under src", "a new branch under price", "price/gift-wrap: a fee". It is false when the folder
// is there already, or when the place that is named is not.
func (p *Project) toMake(v treeView, feature string) (wanted, bool, error) {
	name, under := point.Asked(feature)
	heading := point.Heading(feature)
	if heading != "" {
		under, name = path.Split(heading) // under keeps its slash, so that it is never a language
	}
	if name == "" && under == "" {
		return wanted{}, false, nil
	}
	root, err := p.treeRoot()
	if err != nil {
		return wanted{}, false, err
	}
	if heading != "" {
		if _, there := p.placeNamed(v, root, heading); there { // however it is written
			return wanted{}, false, nil
		}
	}
	at := wanted{folder: root, name: name}
	if under != "" && !slices.Contains(slices.Collect(maps.Values(sourceLanguages)), under) {
		folder, there := p.placeNamed(v, root, under)
		if !there {
			return wanted{}, false, nil
		}
		at.folder = folder
	}
	at.part = v.partIn(at.folder)
	if name == "" {
		return at, at.folder != root, nil // without a name the root alone says nothing
	}
	_, err = os.Lstat(filepath.Join(p.folder, filepath.FromSlash(path.Join(at.folder, name))))
	if err == nil || !errors.Is(err, fs.ErrNotExist) {
		return wanted{}, false, err
	}
	return at, true, nil
}

// partOfNamedFile is the part in which the files lie that a request names, or "". The map
// need not list them: a file may have been written after it was drawn, or not yet. Files that
// follow "in" or "under" count before others. It is "" when the files lie in several parts, or
// the request also names a folder of another one as its place.
func (p *Project) partOfNamedFile(v treeView, query string) (string, error) {
	named := point.FilePaths(query)
	if len(named) == 0 {
		return "", nil
	}
	root, err := p.treeRoot()
	if err != nil {
		return "", err
	}
	said := point.Mentioned(query) // in small letters
	if after := slices.DeleteFunc(slices.Clone(named), func(file string) bool {
		return !slices.Contains(said, strings.ToLower(file))
	}); len(after) > 0 {
		named = after
	}
	one := ""
	for _, file := range named {
		id := p.partOfFile(v, root, file)
		if id == "" || one != "" && id != one {
			return "", nil
		}
		one = id
	}
	for _, word := range placeWords(query) {
		if folder, there := p.placeNamed(v, root, word); there && folder != root && v.partIn(folder) != one {
			return "", nil
		}
	}
	return one, nil
}

// partOfFile is the part that lists a file, or else that of the nearest card above it. It is
// "" when the file's folder is not there.
func (p *Project) partOfFile(v treeView, root, file string) string {
	for _, x := range v.drawing.Parts {
		for _, f := range x.Files {
			if f == file || f == path.Join(root, file) {
				return x.ID
			}
		}
	}
	folder, there := root, true
	if dir := path.Dir(file); dir != root {
		folder, there = p.placeNamed(v, root, dir)
	}
	for ; there; folder = path.Dir(folder) {
		if id := v.partIn(folder); id != "" || folder == root || folder == "." {
			return id
		}
	}
	return ""
}

// placeNamed is the folder that a word of the user stands for: the root, an address, or the
// one branch whose folder has that name.
func (p *Project) placeNamed(v treeView, root, word string) (string, bool) {
	word = strings.TrimSuffix(strings.TrimPrefix(word, "./"), "/")
	if word == "root" || word == root || word == path.Base(root) {
		return root, true
	}
	if !fs.ValidPath(word) || word == "." || files.Hidden(word+"/") {
		return "", false
	}
	if root != "." {
		word = strings.TrimPrefix(word, root+"/")
	}
	folder := path.Join(root, word)
	for _, c := range v.cards { // the map knows how the name is written
		if strings.EqualFold(c.Folder, folder) {
			return c.Folder, true
		}
	}
	if info, err := os.Lstat(filepath.Join(p.folder, filepath.FromSlash(folder))); err == nil && info.IsDir() {
		return folder, true
	}
	var found []string
	for _, c := range v.cards {
		if c.File != "" && strings.EqualFold(path.Base(c.Folder), word) && !slices.Contains(found, c.Folder) {
			found = append(found, c.Folder)
		}
	}
	if len(found) != 1 {
		return "", false
	}
	return found[0], true
}

// partIn is the part whose card lies in this folder, or else the only part there, or "".
func (v treeView) partIn(folder string) string {
	var parts []string
	for id, c := range v.cards {
		if c.Folder != folder {
			continue
		}
		if c.File != "" {
			return id
		}
		parts = append(parts, id)
	}
	if len(parts) != 1 {
		return ""
	}
	return parts[0]
}

// fitting finds the parts for a feature, the best first. What the code of the parts says is
// read when code is true, or when only descriptions speak for the best one.
func (p *Project) fitting(ctx context.Context, v treeView, feature string, code bool) ([]point.Match, error) {
	evidence, err := p.evidence(ctx, v.drawing)
	if err != nil {
		return nil, err
	}
	root, err := p.treeRoot()
	if err != nil {
		return nil, err
	}
	var named []string
	for _, word := range placeWords(feature) {
		if folder, there := p.placeNamed(v, root, word); there && folder != root {
			for id, c := range v.cards {
				if c.Folder == folder {
					named = append(named, id)
				}
			}
		}
	}
	found := point.Find(pointMap(v.drawing), v.cards, feature, evidence, sourceLanguages, named)
	if !code && !point.Described(found) {
		return found, nil
	}
	return p.byCode(ctx, v, found, feature)
}

// placeWords are the words by which a request names a folder that is there as its place.
func placeWords(feature string) []string {
	name, _ := point.Asked(feature)
	if heading := point.Heading(feature); heading != "" {
		name = heading
	}
	words := point.Mentioned(feature)
	if name != "" {
		words = append(words, name)
	}
	return words
}

// byCode adds the parts whose code has the words of the feature, and tells equal ones apart
// by them.
func (p *Project) byCode(ctx context.Context, v treeView, matches []point.Match, feature string) ([]point.Match, error) {
	in := map[string]string{} // a file with code to its part
	var paths []string
	for _, x := range v.drawing.Parts {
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
		return nil, err
	}
	return said.Add(matches, v.cards), nil
}

func (v treeView) has(folder string) bool {
	for _, c := range v.cards {
		if c.File != "" && c.Folder == folder {
			return true
		}
	}
	return false
}

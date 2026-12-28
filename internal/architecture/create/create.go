package create

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"path"
	"regexp"
	"slices"
	"strings"
)

// Map is a whole map.
type Map struct {
	NoConnections bool // the engine omitted connections from its answer
	Omissions     []string
	Imports       map[string]string
	Title         string
	Parts         []Part
	Lines         []Line
	Areas         []Area
}

// Part names its own files one by one.
type Part struct {
	ID, Name, Does, Parent string
	Files                  []string
}

// Line says that one part uses another.
type Line struct {
	ID, From, To, Label string
	Stated              bool // the engine says so; the code read does not show it
	Package             bool // both parts are in one Go package, so it is no import
}

// Area is a named group of parts.
type Area struct {
	ID, Name string
	Parts    []string
}

// Use is one use between two files.
type Use struct {
	From, Name string
	To         []string
	Package    bool // between files of one Go package
}

// Order says what to draw.
type Order struct {
	Source map[string]bool
	Files  []string // the paths of the project's files
	Uses   []Use
	Before *Map   // the map to revise, or nil
	Wish   string // the user's sentence, or ""
}

// Needs is what a draft gets from its father.
type Needs struct {
	Ask   func(ctx context.Context, text string) (string, error) // the whole reply of the engine
	Check func(Map) []string                                     // everything that is wrong with a map
	Tell  func(line string)                                      // a plain line for the user
}

// rounds is how often the engine may correct its answer.
const rounds = 3

// Draft asks an engine to divide the project into parts, and makes the exact map
// from its answer, keeping stated connections distinct from imports.
func Draft(ctx context.Context, o Order, n Needs) (Map, error) {
	question := write(o)
	text := question
	var fallback Map
	var reasons []string
	for round := 1; ; round++ {
		answer, err := n.Ask(ctx, text)
		if err != nil {
			if len(fallback.Parts) > 0 && ctx.Err() == nil {
				return fallback, nil
			}
			return Map{}, err
		}
		m, wrong := build(o, answer, n.Check)
		if len(m.Parts) == 0 {
			for _, reason := range wrong {
				if !slices.Contains(reasons, reason) {
					reasons = append(reasons, reason)
				}
			}
		} else if invalid := n.Check(m); len(invalid) > 0 {
			wrong = invalid
			if !slices.Contains(reasons, "the parts do not form a valid map") {
				reasons = append(reasons, "the parts do not form a valid map")
			}
		} else if len(wrong) == 0 {
			return m, nil
		} else {
			fallback = m
		}
		if round == rounds {
			if len(fallback.Parts) > 0 {
				return fallback, nil
			}
			return Map{}, errors.New("I could not draw the map because " + strings.Join(reasons, ", and ") + ".")
		}
		n.Tell("I asked the engine to clarify how the files fit together.")
		if len(wrong) > 60 {
			wrong = append(wrong[:60:60], fmt.Sprintf("and %d more", len(wrong)-60))
		}
		text = question + "\n\nYour last answer was:\n" + answer + "\n\nIt is refused, because:\n- " + strings.Join(wrong, "\n- ") + "\n\nAnswer again with the whole corrected JSON object."
	}
}

type connection struct {
	From, To, Label string
	inferred        bool
}

type answered struct {
	Title string `json:"title"`
	Parts []struct {
		ID     string   `json:"id"`
		Name   string   `json:"name"`
		Does   string   `json:"does"`
		Parent string   `json:"parent"`
		Files  []string `json:"files"`
	} `json:"parts"`
	Lines []connection `json:"lines"`
	Links []connection `json:"links"`
	Areas []struct {
		ID    string   `json:"id"`
		Name  string   `json:"name"`
		Parts []string `json:"parts"`
	} `json:"areas"`
}

var validID = regexp.MustCompile(`^[a-z0-9][a-z0-9-]*$`)

// build makes the map from an answer, or says what is wrong with the answer.
func build(o Order, text string, check func(Map) []string) (Map, []string) {
	begin, end := strings.Index(text, "{"), strings.LastIndex(text, "}")
	if begin < 0 || end < begin {
		return Map{}, []string{"the engine returned no drawing"}
	}
	var a answered
	// A field of the wrong type leaves the other fields available.
	var mismatch *json.UnmarshalTypeError
	if err := json.Unmarshal([]byte(text[begin:end+1]), &a); err != nil && !errors.As(err, &mismatch) {
		return Map{}, []string{"the drawing could not be read"}
	}
	// Unrequested lines in older drawings include guesses about imports.
	if o.Wish == "" {
		for i := range a.Lines {
			a.Lines[i].inferred = true
		}
	}
	a.Lines = append(a.Lines, a.Links...)
	m := Map{Title: a.Title, NoConnections: o.Wish != "" && len(a.Lines) == 0}
	at := map[string]int{}
	claims := map[string]string{} // a file, or a folder with a closing slash, to a part
	files, folders := map[string]bool{}, map[string]bool{"": true}
	for _, f := range o.Files {
		files[f] = true
		for i := range len(f) {
			if f[i] == '/' {
				folders[f[:i+1]] = true
			}
		}
	}
	var problems []string
	problem := func(s string) {
		if !slices.Contains(problems, s) {
			problems = append(problems, s)
		}
	}
	if mismatch != nil {
		problem("some details could not be read")
	}
	if strings.TrimSpace(m.Title) == "" {
		problem("the drawing has no title")
		m.Title = "Project"
	}
	if len(a.Parts) == 0 {
		problem("the drawing has no parts")
	}
	repair, duplicate := false, false
	renamed := map[string]string{}
	claimed := map[string]bool{}
	nextPart := 1
	for _, p := range a.Parts {
		if _, exists := at[p.ID]; exists || !validID.MatchString(p.ID) {
			problem("some parts lack distinct references")
			repair = true
			original := p.ID
			for {
				p.ID = fmt.Sprintf("part-%d", nextPart)
				nextPart++
				if _, used := at[p.ID]; !used {
					break
				}
			}
			if original != "" && renamed[original] == "" {
				if _, exists := at[original]; !exists {
					renamed[original] = p.ID
				}
			}
		}
		if strings.TrimSpace(p.Name) == "" {
			problem("some parts have no name")
			p.Name = fmt.Sprintf("Part %d", len(m.Parts)+1)
		}
		if len(p.Files) == 0 {
			problem("some parts list no files")
		}
		claimed[p.ID] = len(p.Files) > 0
		at[p.ID] = len(m.Parts)
		m.Parts = append(m.Parts, Part{ID: p.ID, Name: p.Name, Does: p.Does, Parent: p.Parent})
		for _, claim := range p.Files {
			if claim == "" {
				continue
			}
			claim = strings.TrimPrefix(claim, "./")
			if !files[claim] {
				claim = strings.TrimSuffix(claim, "/") + "/"
				if claim == "/" || claim == "./" {
					claim = ""
				}
				if !folders[claim] {
					repair = true
					problem("some parts refer to missing files")
					continue
				}
			}
			if other, ok := claims[claim]; ok && other != p.ID {
				problem("some files are named in two parts")
				duplicate = true
				repair = true
				continue
			}
			claims[claim] = p.ID
		}
	}

	if duplicate {
		m.Omissions = append(m.Omissions, "When two parts listed the same file or folder, I kept it in the first part.")
	}
	resolve := func(id string) string {
		if replacement := renamed[id]; replacement != "" {
			return replacement
		}
		return id
	}
	for i, p := range m.Parts {
		m.Parts[i].Parent = resolve(p.Parent)
	}
	for i, l := range a.Lines {
		a.Lines[i].From, a.Lines[i].To = resolve(l.From), resolve(l.To)
	}
	for _, area := range a.Areas {
		for i, id := range area.Parts {
			area.Parts[i] = resolve(id)
		}
	}
	var free []string
	for _, f := range o.Files {
		id, ok := claims[f]
		for i := len(f) - 1; i >= 0 && !ok; i-- { // the nearest folder wins
			if f[i] == '/' {
				id, ok = claims[f[:i+1]]
			}
		}
		if !ok {
			id, ok = claims[""]
		}
		if ok {
			p := &m.Parts[at[id]]
			p.Files = append(p.Files, f)
		} else {
			free = append(free, f)
		}
	}
	if len(free) == len(o.Files) {
		for _, l := range a.Lines {
			_, from := at[l.From]
			_, to := at[l.To]
			if !from || !to {
				problem("some links refer to unknown parts")
			} else if l.From == l.To {
				problem("some links point back to the same part")
			}
		}
		problem("no part names a file in the project")
		return Map{}, problems
	}
	free = slices.DeleteFunc(free, func(f string) bool { return !o.Source[f] })
	full := occupied(m.Parts, at)
	// An empty group and unassigned files may belong together. Ask for
	// clarification while keeping the complete drawing in reserve.
	var retry []string
	for _, p := range m.Parts {
		if !full[p.ID] && !claimed[p.ID] && len(free) > 0 {
			retry = check(m)
			break
		}
	}
	m.Parts = slices.DeleteFunc(m.Parts, func(p Part) bool { return !full[p.ID] })
	m.Parts = addFolders(m.Parts, free, at)
	// A refresh recomputes imports, but the code cannot recover stated links.
	if o.Before != nil && (o.Wish == "" || a.Links == nil) {
		for _, l := range o.Before.Lines {
			a.Lines = append(a.Lines, connection{From: l.From, To: l.To, Label: l.Label})
		}
	}
	m.connect(o.Uses, a, full)
	if o.Before != nil && o.Wish != "" && a.Links != nil {
		present := map[string]bool{}
		for _, line := range m.Lines {
			present[line.ID] = true
		}
		names := map[string]string{}
		for _, part := range o.Before.Parts {
			names[part.ID] = part.Name
		}
		for _, line := range o.Before.Lines {
			if !present[line.ID] {
				m.Omissions = append(m.Omissions, fmt.Sprintf("The revised map leaves out the connection from %s to %s (%s).", names[line.From], names[line.To], line.Label))
			}
		}
	}
	areas := map[string]bool{}
	for _, area := range a.Areas {
		area.Parts = slices.DeleteFunc(area.Parts, func(id string) bool { return !full[id] })
		if len(area.Parts) == 0 || area.ID == "" || areas[area.ID] || strings.TrimSpace(area.Name) == "" {
			continue
		}
		areas[area.ID] = true
		m.Areas = append(m.Areas, Area{ID: area.ID, Name: area.Name, Parts: area.Parts})
	}
	if repair {
		retry = append(retry, problems...)
	}
	return m, retry
}

// occupied keeps groups with files at any depth.
func occupied(parts []Part, at map[string]int) map[string]bool {
	// Detach dangling parents and break cycles before following ancestors.
	for i := range parts {
		seen := map[string]bool{}
		for j := i; parts[j].Parent != ""; {
			seen[parts[j].ID] = true
			parent := parts[j].Parent
			k, ok := at[parent]
			if !ok || seen[parent] {
				parts[j].Parent = ""
				break
			}
			j = k
		}
	}
	full := map[string]bool{}
	for _, p := range parts {
		if len(p.Files) == 0 {
			continue
		}
		for id := p.ID; id != "" && !full[id]; {
			index, ok := at[id]
			if !ok {
				break
			}
			full[id] = true
			id = parts[index].Parent
		}
	}
	return full
}

func addFolders(parts []Part, free []string, at map[string]int) []Part {
	byFolder := map[string]int{}
	next := 1
	for _, f := range free {
		dir := path.Dir(f)
		i, ok := byFolder[dir]
		if !ok {
			id := ""
			for {
				id = fmt.Sprintf("folder-%d", next)
				next++
				if _, used := at[id]; !used {
					break
				}
			}
			name := dir
			if dir == "." {
				name = "Project files"
			}
			i = len(parts)
			byFolder[dir] = i
			parts = append(parts, Part{ID: id, Name: name})
		}
		parts[i].Files = append(parts[i].Files, f)
	}
	return parts
}

func (m *Map) connect(uses []Use, a answered, full map[string]bool) {
	m.Lines = Lines(m.Parts, uses)
	m.Imports = map[string]string{}
	atLine := map[string]int{}
	for i, l := range m.Lines {
		atLine[l.ID] = i
	}
	names := map[string]string{}
	for _, part := range m.Parts {
		names[part.ID] = part.Name
	}
	families := runtimes(m.Parts)
	for _, said := range a.Lines {
		id := said.From + ">" + said.To
		_, exists := atLine[id]
		label := strings.TrimSpace(said.Label)
		if strings.ContainsAny(label, "{}\r\n") || strings.HasPrefix(label, "[") && json.Valid([]byte(label)) {
			label = ""
		}
		reason := ""
		switch {
		case !full[said.From] || !full[said.To]:
			reason = "a part is missing from the map"
		case said.From == said.To:
			reason = "both ends are in the same part"
		case !exists && strings.EqualFold(label, "imports"):
			reason = "I found no import"
		case !exists && said.inferred && !crossRuntime(families[said.From], families[said.To]):
			// Older drawings use lines for inferred imports as well as runtime calls.
			reason = "I could not verify the suggested import"
		}
		if reason != "" {
			name := func(id string) string {
				if names[id] != "" {
					return names[id]
				}
				return "an unknown part"
			}
			description := name(said.From) + " to " + name(said.To)
			if label != "" {
				description += " (" + label + ")"
			}
			m.Omissions = append(m.Omissions, "I left out "+description+" because "+reason+".")
			continue
		}
		if i, ok := atLine[id]; ok {
			line := &m.Lines[i]
			if label == "" || label == line.Label {
				continue
			}
			if !line.Stated && m.Imports[id] == "" {
				m.Imports[id] = line.Label
				line.Label = label
			} else if !slices.Contains(strings.Split(line.Label, ", "), label) {
				line.Label += ", " + label
			}
		} else {
			if label == "" {
				label = "Stated connection"
			}
			atLine[id] = len(m.Lines)
			m.Lines = append(m.Lines, Line{ID: id, From: said.From, To: said.To, Label: label, Stated: true})
		}
	}
}

// Lines draws uses between distinct file owners, even when one contains the other.
func Lines(parts []Part, uses []Use) []Line {
	owner := map[string]string{}
	for _, p := range parts {
		for _, file := range p.Files {
			owner[file] = p.ID
		}
	}
	var out []Line
	at := map[string]int{}
	add := func(from, to string, inside bool) *Line {
		id := from + ">" + to
		if inside { // two parts can have an import between them as well
			id += ">package"
		}
		if _, ok := at[id]; !ok {
			at[id] = len(out)
			out = append(out, Line{ID: id, From: from, To: to, Package: inside})
		}
		return &out[at[id]]
	}
	names := map[string][]string{}
	for _, u := range uses {
		from := owner[u.From]
		seen := map[string]bool{}
		for _, f := range u.To {
			to := owner[f]
			if from == "" || to == "" || seen[to] || from == to {
				continue
			}
			seen[to] = true
			l := add(from, to, u.Package)
			if len(names[l.ID]) < 3 && !(u.Package && slices.Contains(names[l.ID], u.Name)) {
				names[l.ID] = append(names[l.ID], u.Name)
				l.Label = "uses " + strings.Join(names[l.ID], ", ")
				if u.Package {
					l.Label += " inside the same package"
				}
			}
		}
	}
	return out
}

func runtimes(parts []Part) map[string]map[string]bool {
	families := map[string]map[string]bool{}
	for _, part := range parts {
		set := map[string]bool{}
		for _, file := range part.Files {
			switch path.Ext(file) {
			case ".go":
				set["go"] = true
			case ".py":
				set["python"] = true
			case ".js", ".jsx", ".mjs", ".cjs", ".ts", ".tsx", ".mts", ".cts", ".vue", ".svelte":
				set["script"] = true
			}
		}
		families[part.ID] = set
	}
	return families
}

func crossRuntime(from, to map[string]bool) bool {
	for family := range from {
		if to[family] {
			return false
		}
	}
	return len(from) > 0 && len(to) > 0
}

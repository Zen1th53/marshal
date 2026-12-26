package create

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
)

// Map is a whole map.
type Map struct {
	Title string
	Parts []Part
	Lines []Line
	Areas []Area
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
}

// Order says what to draw.
type Order struct {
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
// from its answer: every file and every line comes from the code.
func Draft(ctx context.Context, o Order, n Needs) (Map, error) {
	question := write(o)
	text := question
	for round := 1; ; round++ {
		answer, err := n.Ask(ctx, text)
		if err != nil {
			return Map{}, err
		}
		m, wrong := build(o, answer)
		if len(wrong) == 0 {
			wrong = n.Check(m)
		}
		if len(wrong) == 0 {
			return m, nil
		}
		if round == rounds {
			return Map{}, errors.New("The engine could not match the parts and links to the project.")
		}
		n.Tell(fmt.Sprintf("The draft was not exact yet (%d things); the engine corrects it.", len(wrong)))
		if len(wrong) > 60 {
			wrong = append(wrong[:60:60], fmt.Sprintf("and %d more", len(wrong)-60))
		}
		text = question + "\n\nYour last answer was:\n" + answer + "\n\nIt is refused, because:\n- " + strings.Join(wrong, "\n- ") + "\n\nAnswer again with the whole corrected JSON object."
	}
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
	Lines []struct {
		From  string `json:"from"`
		To    string `json:"to"`
		Label string `json:"label"`
	} `json:"lines"`
	Areas []struct {
		ID    string   `json:"id"`
		Name  string   `json:"name"`
		Parts []string `json:"parts"`
	} `json:"areas"`
}

// build makes the map from an answer, or says what is wrong with the answer.
func build(o Order, text string) (Map, []string) {
	begin, end := strings.Index(text, "{"), strings.LastIndex(text, "}")
	if begin < 0 || end < begin {
		return Map{}, []string{"the answer has no JSON object"}
	}
	var a answered
	if err := json.Unmarshal([]byte(text[begin:end+1]), &a); err != nil {
		return Map{}, []string{"the JSON cannot be read: " + err.Error()}
	}
	m := Map{Title: a.Title}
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
	var wrong []string
	for _, p := range a.Parts {
		at[p.ID] = len(m.Parts)
		m.Parts = append(m.Parts, Part{ID: p.ID, Name: p.Name, Does: p.Does, Parent: p.Parent})
		for _, claim := range p.Files {
			claim = strings.TrimPrefix(claim, "./")
			if !files[claim] {
				claim = strings.TrimSuffix(claim, "/") + "/"
				if claim == "/" || claim == "./" {
					claim = ""
				}
				if !folders[claim] {
					wrong = append(wrong, fmt.Sprintf("%s of the part %q is neither a file nor a folder of the project", strings.TrimSuffix(claim, "/"), p.ID))
					continue
				}
			}
			if other, ok := claims[claim]; ok && other != p.ID {
				wrong = append(wrong, fmt.Sprintf("%q is claimed by two parts, %q and %q", claim, other, p.ID))
				continue
			}
			claims[claim] = p.ID
		}
	}
	if len(wrong) > 0 {
		return Map{}, wrong
	}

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
		}
	}
	m.Lines = Lines(m.Parts, o.Uses)
	atLine := map[string]int{}
	for i, l := range m.Lines {
		atLine[l.ID] = i
	}
	for _, said := range a.Lines {
		_, from := at[said.From]
		_, to := at[said.To]
		if !from || !to || said.From == said.To {
			return Map{}, []string{"A line must join two different parts of the map."}
		}
		id := said.From + ">" + said.To
		if i, ok := atLine[id]; ok {
			if strings.TrimSpace(said.Label) != "" {
				m.Lines[i].Label = said.Label
			}
		} else {
			atLine[id] = len(m.Lines)
			m.Lines = append(m.Lines, Line{ID: id, From: said.From, To: said.To, Label: said.Label, Stated: true})
		}
	}
	for _, area := range a.Areas {
		m.Areas = append(m.Areas, Area{ID: area.ID, Name: area.Name, Parts: area.Parts})
	}
	return m, nil
}

// Lines draws uses between distinct parts, excluding their ancestors.
func Lines(parts []Part, uses []Use) []Line {
	owner := map[string]string{}
	parent := map[string]string{}
	for _, p := range parts {
		for _, file := range p.Files {
			owner[file] = p.ID
		}
		parent[p.ID] = p.Parent
	}
	inside := func(id, other string) bool {
		for range len(parent) + 1 { // a circle of parents is refused later
			if id == other {
				return true
			}
			if id = parent[id]; id == "" {
				return false
			}
		}
		return true
	}
	var out []Line
	at := map[string]int{}
	add := func(from, to string) *Line {
		id := from + ">" + to
		if _, ok := at[id]; !ok {
			at[id] = len(out)
			out = append(out, Line{ID: id, From: from, To: to})
		}
		return &out[at[id]]
	}
	names := map[string][]string{}
	for _, u := range uses {
		from := owner[u.From]
		seen := map[string]bool{}
		for _, f := range u.To {
			to := owner[f]
			if from == "" || to == "" || seen[to] || inside(from, to) || inside(to, from) {
				continue
			}
			seen[to] = true
			l := add(from, to)
			if len(names[l.ID]) < 3 {
				names[l.ID] = append(names[l.ID], u.Name)
				l.Label = "uses " + strings.Join(names[l.ID], ", ")
			}
		}
	}
	return out
}

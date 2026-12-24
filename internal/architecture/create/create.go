package create

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"
)

// The kinds of an event that an engine sends.
const (
	Text     = "text"
	Finished = "finished"
	Failed   = "failed"
)

// Event is one event of the engine's reply. Pass is the event as the father
// gave it; what is not text is handed on to the user untouched.
type Event struct {
	Kind          string
	Text          string // a piece of text, or why it failed
	Engine, Model string
	In, Out       int
	Pass          any
}

// Facts are the facts of all engine replies together.
type Facts struct {
	Engine, Model string
	In, Out       int
	Took          time.Duration
}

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

// File is a file of the project.
type File struct {
	Path   string
	Source bool
}

// Use is one use between two files.
type Use struct {
	From, Name string
	To         []string
}

// Order says what to draw.
type Order struct {
	Files  []File
	Uses   []Use
	Before *Map   // the map to revise, or nil
	Wish   string // the user's sentence, or ""
}

// Needs is what a draft gets from its father.
type Needs struct {
	Ask   func(ctx context.Context, text string) <-chan Event
	Check func(Map) []string // everything that is wrong with a map
	Tell  func(line string)  // a plain line for the user
	Pass  func(event any)    // an engine's event for the user
}

// rounds is how often the engine may correct its answer.
const rounds = 3

// Draft asks an engine to divide the project into parts, and makes the exact map
// from its answer: every file and every line comes from the code.
func Draft(ctx context.Context, o Order, n Needs) (Map, Facts, error) {
	begun := time.Now()
	var facts Facts
	question := write(o)
	text := question
	for round := 1; ; round++ {
		answer, err := reply(ctx, n, text, &facts)
		facts.Took = time.Since(begun)
		if err != nil {
			return Map{}, facts, err
		}
		m, wrong := build(o, answer)
		if len(wrong) == 0 {
			wrong = n.Check(m)
		}
		if len(wrong) == 0 {
			return m, facts, nil
		}
		if round == rounds {
			return Map{}, facts, fmt.Errorf("the engine could not divide the project exactly: %s", wrong[0])
		}
		n.Tell(fmt.Sprintf("The draft was not exact yet (%d things); the engine corrects it.", len(wrong)))
		if len(wrong) > 60 {
			wrong = append(wrong[:60:60], fmt.Sprintf("and %d more", len(wrong)-60))
		}
		text = question + "\n\nYour last answer was:\n" + answer + "\n\nIt is refused, because:\n- " + strings.Join(wrong, "\n- ") + "\n\nAnswer again with the whole corrected JSON object."
	}
}

func reply(ctx context.Context, n Needs, text string, facts *Facts) (string, error) {
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	var b strings.Builder
	for e := range n.Ask(ctx, text) {
		switch e.Kind {
		case Text:
			b.WriteString(e.Text) // JSON; the user never sees it
		case Finished:
			facts.Engine, facts.Model = e.Engine, e.Model
			facts.In, facts.Out = facts.In+e.In, facts.Out+e.Out
			return b.String(), nil
		case Failed:
			return "", errors.New(e.Text)
		default:
			n.Pass(e.Pass)
		}
	}
	if err := ctx.Err(); err != nil {
		return "", err
	}
	return "", errors.New("the engine stopped without an answer")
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
		files[f.Path] = true
		for i := range len(f.Path) {
			if f.Path[i] == '/' {
				folders[f.Path[:i+1]] = true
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
	owner := map[string]string{}
	for _, f := range o.Files {
		id, ok := claims[f.Path]
		for i := len(f.Path) - 1; i >= 0 && !ok; i-- { // the nearest folder wins
			if f.Path[i] == '/' {
				id, ok = claims[f.Path[:i+1]]
			}
		}
		if !ok {
			id, ok = claims[""]
		}
		if ok {
			owner[f.Path] = id
			p := &m.Parts[at[id]]
			p.Files = append(p.Files, f.Path)
		}
	}
	m.Lines = lines(o, a, m, owner)
	for _, area := range a.Areas {
		m.Areas = append(m.Areas, Area{ID: area.ID, Name: area.Name, Parts: area.Parts})
	}
	return m, nil
}

// lines draws a line for every use between two parts. The engine only words
// them; a line that only the engine knows is marked as stated.
func lines(o Order, a answered, m Map, owner map[string]string) []Line {
	parent := map[string]string{}
	for _, p := range m.Parts {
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
	for _, u := range o.Uses {
		from, to := owner[u.From], ""
		for _, f := range u.To {
			id := owner[f]
			if id == "" || from == "" || inside(from, id) || inside(id, from) {
				to = ""
				break
			}
			if to == "" {
				to = id
			}
		}
		if to == "" {
			continue
		}
		l := add(from, to)
		if len(names[l.ID]) < 3 {
			names[l.ID] = append(names[l.ID], u.Name)
			l.Label = "uses " + strings.Join(names[l.ID], ", ")
		}
	}
	for _, said := range a.Lines {
		_, from := parent[said.From]
		_, to := parent[said.To]
		if !from || !to || inside(said.From, said.To) || inside(said.To, said.From) {
			continue
		}
		_, known := at[said.From+">"+said.To]
		l := add(said.From, said.To)
		l.Stated = l.Stated || !known
		if strings.TrimSpace(said.Label) != "" {
			l.Label = said.Label
		}
	}
	return out
}

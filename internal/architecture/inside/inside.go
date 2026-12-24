package inside

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"
)

// Part is the part to look into, with the files of the parts in it.
type Part struct {
	ID, Name, Does string
	Files          []string
}

// Answer is what an engine read in a part. State is that of the part's files. Engine
// and Model are who read it, for the screen.
type Answer struct {
	Part      string     `json:"part"`
	State     string     `json:"state"`
	Made      time.Time  `json:"made"`
	Engine    string     `json:"engine,omitempty"`
	Model     string     `json:"model,omitempty"`
	Functions []Function `json:"functions"`
	Flows     []Flow     `json:"flows"`
}

// Function is one thing that the part does.
type Function struct {
	Name   string `json:"name"`
	Status string `json:"status"` // "works", "partial", "stub" or "dead"
	Why    string `json:"why"`
	File   string `json:"file"`
}

// Flow is one thing that happens in the part, step by step.
type Flow struct {
	Name  string `json:"name"`
	Steps []Step `json:"steps"`
	Moves []Move `json:"moves"`
}

// Step is one step, or a state that something can be in.
type Step struct {
	ID   string `json:"id"`
	Name string `json:"name"`
	Who  string `json:"who"`
	Kind string `json:"kind"` // "step", "state" that something can be in, or "decision"
	File string `json:"file"`
}

// Move leads from one step to the next.
type Move struct {
	From string `json:"from"`
	To   string `json:"to"`
	When string `json:"when"`
}

const rules = `Look into one part of this software project and say what happens in it. Read its code; do not guess from names. Change nothing in the project.

Answer with one JSON object and nothing else:
{"functions": [{"name": "...", "status": "works", "why": "one short sentence", "file": "folder/file.go"}],
 "flows": [{"name": "...", "steps": [{"id": "small-letters-and-hyphens", "name": "...", "who": "who or what does it", "kind": "step", "file": "folder/file.go"}], "moves": [{"from": "id", "to": "id", "when": "the condition, or empty"}]}]}

Rules:
- "functions" are what the part does for a user or for the other parts: at most 30, not every function in the code.
- "status" is "works" when the code does all of it, "partial" when something of it is missing in the code, "stub" when there is only a beginning that does nothing, "dead" when nothing uses it.
- "flows" are the most important things that happen there step by step: at most 4, with at most 20 steps each. "kind" is "step", "decision" where the way divides, or "state" when it is a state that something can be in. Leave "flows" empty when nothing happens in steps.
- "file" is one of the files below, exactly as written there.
- Write "name", "why", "who" and "when" for a person who does not know the code.
`

// rounds is how often the engine may answer. After that, what is wrong is left out.
const rounds = 2

// mostListed is how many files are named.
const mostListed = 3000

// Read asks an engine about a part. ask sends a text and returns the whole reply.
func Read(ctx context.Context, p Part, ask func(ctx context.Context, text string) (string, error)) (Answer, error) {
	question := fmt.Sprintf("%s\nThe part is %q. %s\nIts files:\n%s\n", rules, p.Name, p.Does, strings.Join(p.Files[:min(mostListed, len(p.Files))], "\n"))
	if n := len(p.Files) - mostListed; n > 0 {
		question += fmt.Sprintf("and %d more in the same folders\n", n)
	}
	text := question
	for round := 1; ; round++ {
		reply, err := ask(ctx, text)
		if err != nil {
			return Answer{}, err
		}
		a, wrong := parse(p, reply)
		if len(wrong) == 0 || round == rounds && len(a.Functions)+len(a.Flows) > 0 {
			a.Part, a.Made = p.ID, time.Now().UTC()
			return a, nil
		}
		if round == rounds {
			return Answer{}, errors.New("the engine could not say what happens in this part: " + wrong[0])
		}
		text = question + "\nYour last answer was:\n" + reply + "\n\nIt is refused, because:\n- " + strings.Join(wrong[:min(40, len(wrong))], "\n- ") + "\n\nAnswer again with the whole corrected JSON object."
	}
}

// parse returns what is right in a reply, and says what is wrong.
func parse(p Part, reply string) (Answer, []string) {
	begin, end := strings.Index(reply, "{"), strings.LastIndex(reply, "}")
	if begin < 0 || end < begin {
		return Answer{}, []string{"the answer has no JSON object"}
	}
	var said Answer
	if err := json.Unmarshal([]byte(reply[begin:end+1]), &said); err != nil {
		return Answer{}, []string{"the JSON cannot be read: " + err.Error()}
	}
	var out Answer
	var wrong []string
	say := func(format string, args ...any) { wrong = append(wrong, fmt.Sprintf(format, args...)) }
	there := func(file *string) {
		if *file != "" && !slices.Contains(p.Files, *file) {
			say("%s is not a file of this part", *file)
			*file = ""
		}
	}
	for _, f := range said.Functions {
		if strings.TrimSpace(f.Name) == "" || !slices.Contains([]string{"works", "partial", "stub", "dead"}, f.Status) {
			say("the function %q needs a name and one of the four states", f.Name)
			continue
		}
		there(&f.File)
		out.Functions = append(out.Functions, f)
	}
	for _, f := range said.Flows {
		ids := map[string]bool{}
		steps := f.Steps
		f.Steps = nil
		for _, s := range steps {
			if s.ID == "" || ids[s.ID] || strings.TrimSpace(s.Name) == "" {
				say("the step %q of %q needs its own id and a name", s.ID, f.Name)
				continue
			}
			if !slices.Contains([]string{"step", "state", "decision"}, s.Kind) {
				s.Kind = "step"
			}
			ids[s.ID] = true
			there(&s.File)
			f.Steps = append(f.Steps, s)
		}
		f.Moves = slices.DeleteFunc(f.Moves, func(m Move) bool {
			bad := !ids[m.From] || !ids[m.To]
			if bad {
				say("a move of %q goes from %q to %q, which are not both steps of it", f.Name, m.From, m.To)
			}
			return bad
		})
		if strings.TrimSpace(f.Name) == "" || len(f.Steps) == 0 {
			say("the flow %q needs a name and steps", f.Name)
			continue
		}
		out.Flows = append(out.Flows, f)
	}
	return out, wrong
}

// Book keeps the last answer for each part in a folder.
type Book struct{ folder string }

// In returns the book in a folder. It does not touch the disk.
func In(folder string) *Book { return &Book{folder: folder} }

// A part's id has only small letters, digits and hyphens.
func (b *Book) file(part string) string { return filepath.Join(b.folder, part+".json") }

// Of returns the answer for a part; found is false when it was never asked for.
func (b *Book) Of(part string) (a Answer, found bool, err error) {
	data, err := os.ReadFile(b.file(part))
	if errors.Is(err, fs.ErrNotExist) {
		return a, false, nil
	}
	if err != nil {
		return a, false, err
	}
	if json.Unmarshal(data, &a) != nil || a.Part != part {
		return Answer{}, false, nil // damaged; it can be asked for again
	}
	return a, true, nil
}

// Keep keeps an answer in place of the one before.
func (b *Book) Keep(a Answer) error {
	data, err := json.Marshal(a)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(b.folder, 0o700); err != nil {
		return err
	}
	f, err := os.CreateTemp(b.folder, "new-*")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	_, err = f.Write(data)
	if closeErr := f.Close(); err == nil {
		err = closeErr
	}
	if err != nil {
		return err
	}
	return os.Rename(f.Name(), b.file(a.Part))
}

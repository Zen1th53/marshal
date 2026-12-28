package tree

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"go/token"
	"regexp"
	"slices"
	"strings"
)

// Branch is a folder that is to be made.
type Branch struct {
	Name, Does string
	Imports    []string // packages of others
}

// Plan is the first tree of a new project.
type Plan struct {
	Name, Does, Language string
	Branches             []Branch
}

const ask = `Plan the first folders of a new software project as a tree: one root and only the branches that this request needs. Change nothing.
A branch never uses another branch. What two of them need is written in each. The root connects them.
If the request asks for nothing to be built, answer only: no project
Otherwise answer with one JSON object of this shape and nothing else:
{"name":"Shop","does":"Runs the shop.","language":"go","branches":[{"name":"accounts","does":"Keeps the customers.","imports":[]},{"name":"orders","does":"Takes orders.","imports":[]}]}
Rules:
- "name" of a branch is a folder name: small letters, digits and _, beginning with a letter.
- "does" is one plain line in the language of the request.
- "language" is go, python, javascript, typescript, vue, svelte, or the name of another one that the request asks for.
- "imports" lists only external packages. Never list another branch.
`

// rounds is how often the engine may give its answer.
const rounds = 2

// Draft asks an engine for the first tree. before is the plan that the user wants
// changed, or nil. An explicit "no project" returns an empty plan.
func Draft(ctx context.Context, request string, before *Plan, check func(map[string]string) string, answer func(context.Context, string) (string, error)) (Plan, error) {
	question := ask
	if before != nil {
		data, err := json.Marshal(before)
		if err != nil {
			return Plan{}, err
		}
		question += "\nThe plan until now is:\n" + string(data) + "\nChange it as the user asks.\n"
	}
	question += "\nThe user's request:\n" + request + "\n"
	text := question
	for round := 1; ; round++ {
		said, err := answer(ctx, text)
		if err != nil {
			return Plan{}, err
		}
		if !strings.Contains(said, "{") && strings.HasPrefix(strings.ToLower(strings.TrimSpace(said)), "no project") {
			return Plan{}, nil
		}
		p, wrong := read(said)
		if wrong == "" {
			wrong = check(initial(p))
		}
		if wrong == "" {
			return p, nil
		}
		if round == rounds {
			return Plan{}, errors.New("the engine could not plan the tree: " + wrong)
		}
		text = question + "\nYour last answer was:\n" + said + "\nIt is refused, because " + wrong + ". Answer again with the whole corrected JSON object.\n"
	}
}

func read(text string) (Plan, string) {
	var p Plan
	begin, end := strings.Index(text, "{"), strings.LastIndex(text, "}")
	if begin < 0 || end < begin || json.Unmarshal([]byte(text[begin:end+1]), &p) != nil {
		return p, "the answer is not one JSON object of the shape"
	}
	if !oneLine(p.Name) || !oneLine(p.Does) || !oneLine(p.Language) || len(p.Branches) == 0 {
		return p, "the tree needs a name, one line on what it does, a language and a branch"
	}
	for i, b := range p.Branches {
		if !NameFits(b.Name) || !oneLine(b.Does) {
			return p, fmt.Sprintf("the branch %q needs a folder name and one line on what it does", b.Name)
		}
		if slices.ContainsFunc(p.Branches[:i], func(x Branch) bool { return x.Name == b.Name }) {
			return p, fmt.Sprintf("two branches are named %q", b.Name)
		}
	}
	return p, ""
}

func oneLine(s string) bool {
	return strings.TrimSpace(s) != "" && !strings.ContainsAny(s, "\x00\r\n\u2028\u2029")
}

var folderName = regexp.MustCompile("^[a-z][a-z0-9_]*$")

// NameFits reports whether a new folder may have this name: it has to be a name in
// every language that a starter is written for. A name that the user or an order gives may
// have hyphens as well; see Grow.
func NameFits(name string) bool { return folderName.MatchString(name) && !token.IsKeyword(name) }

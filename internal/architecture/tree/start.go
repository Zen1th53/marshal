package tree

import (
	"context"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"go/token"
	"maps"
	"os"
	"path"
	"regexp"
	"slices"
	"strings"
)

// Needs are supplied for the first feature request. Ask is a read-only engine
// turn. Prepare handles the user's Git choice and stages only the listed paths.
type Needs struct {
	Ask     func(ctx context.Context, prompt string) (string, error)
	Choose  func(ctx context.Context, question string, choices []string) (string, error)
	Prepare func(ctx context.Context, files []string) error
	Suggest func(ctx context.Context, feature string, before Reading) (Growth, error)
}

type Branch struct {
	Name, Does string
	Imports    []string
}

type plan struct {
	Name, Does, Language string
	Branches             []Branch
}

const prompt = `Plan one root and only the branches needed for this request. Change nothing.
Return only JSON of this shape, with one-line jobs and lowercase folder names that are valid package names.
{"name":"Shop","does":"Runs the shop.","language":"go","branches":[{"name":"accounts","does":"Manages accounts.","imports":[]},{"name":"orders","does":"Takes orders.","imports":[]}]}
Use go, python, javascript, typescript, vue or svelte. List external dependencies per branch. The request follows.
`

type card struct {
	Address  string    `json:"address"`
	Does     string    `json:"does"`
	Children []string  `json:"children"`
	Imports  *[]string `json:"imports,omitempty"`
}

// Part keeps the slash address separate from the map key.
type Part struct {
	ID, Address, Parent, Name, Does string
	Files                           []string
}

func partID(address string) string {
	if address == "" {
		return "root"
	}
	return "node-" + hex.EncodeToString([]byte(address))
}

func oneLine(s string) bool {
	return strings.TrimSpace(s) != "" && !strings.ContainsAny(s, "\x00\r\n\u2028\u2029")
}

var folderName = regexp.MustCompile("^[a-z][a-z0-9_]*$")

func (b Branch) valid() bool {
	return folderName.MatchString(b.Name) && token.IsIdentifier(b.Name) && oneLine(b.Does)
}

func (p plan) question() (string, error) {
	if !oneLine(p.Name) || !oneLine(p.Does) || len(p.Branches) == 0 {
		return "", errors.New("The tree needs a root and a job for each branch.")
	}
	var q strings.Builder
	fmt.Fprintf(&q, "%s (%s) — %s", p.Name, p.Language, p.Does)
	seen := map[string]bool{}
	for _, b := range p.Branches {
		if !b.valid() || seen[b.Name] {
			return "", errors.New("Each branch needs its own folder name and a job.")
		}
		seen[b.Name] = true
		fmt.Fprintf(&q, "\n%s — %s", b.Name, b.Does)
	}
	return q.String(), nil
}

const rules = `# Project tree

The root is src. Read node.json at the address you need before editing.
Each folder is a node. Its address is its slash path from src.
Give every new node a one-line job and list it in its parent's children.
Fix existing behavior where it lives. Grow features under the closest
suitable parent or add a head at the root.

Each writer owns one branch and changes only files below that head.
Import only direct children within the project. Copy and adapt behavior
needed in another branch. List external dependencies in the head's imports.
Leave connections outside the branch to the joiner.
`

type starter map[string]string

func (s starter) add(dir, language, address string, b Branch, children []string) (Part, error) {
	c := card{Address: address, Does: b.Does, Children: children}
	part := Part{ID: partID(address), Address: address, Name: b.Name, Does: b.Does}
	pkg := "main"
	if address != "" {
		pkg = b.Name
		imports := append([]string{}, b.Imports...)
		c.Imports = &imports
		part.Parent = partID(parent(address))
	}
	data, err := json.MarshalIndent(c, "", "  ")
	if err != nil {
		return Part{}, err
	}
	put := func(name, text string) {
		file := path.Join(dir, name)
		s[file] = text
		part.Files = append(part.Files, file)
	}
	put("node.json", string(data)+"\n")
	switch language {
	case "go":
		put("doc.go", "// "+b.Does+"\n//\n// Address: "+address+"\npackage "+pkg+"\n")
		if address == "" {
			put("main.go", "package main\n\nfunc main() {}\n")
		}
	case "python":
		put("__init__.py", "# "+b.Does+"\n")
		if address == "" {
			put("__main__.py", "def main():\n    pass\n\n\nif __name__ == \"__main__\":\n    main()\n")
		}
	case "javascript", "typescript", "vue", "svelte":
		ext := ".js"
		if language == "typescript" {
			ext = ".ts"
		}
		if address == "" {
			put("main"+ext, "// "+b.Does+"\nfunction main() {}\nmain()\n")
		} else {
			put("index"+ext, "// "+b.Does+"\nexport {}\n")
		}
	default:
		return Part{}, errors.New("The tree needs a supported project language.")
	}
	return part, nil
}

// Result describes the choice and its files. Before belongs to an existing
// project. JoinFile and JoinChange are set only for an approved connection.
type Result struct {
	Choice, Note               string
	Parts                      []Part
	Files                      []string
	Before                     Reading
	Head, JoinFile, JoinChange string
}

// Start builds the preview and the eventual map from the same cards.
func Start(ctx context.Context, folder, request string, n Needs) (Result, error) {
	if n.Ask == nil || n.Choose == nil {
		return Result{}, errors.New("The tree planner is unavailable.")
	}
	text, err := n.Ask(ctx, prompt+request)
	if err != nil {
		return Result{}, err
	}
	var p plan
	if json.Unmarshal([]byte(text), &p) != nil {
		return Result{}, errors.New("The tree plan could not be read.")
	}
	q, err := p.question()
	if err != nil {
		return Result{}, err
	}
	s := starter{"TREE.md": rules}
	children := []string{}
	var r Result
	for _, b := range p.Branches {
		children = append(children, b.Name)
		part, err := s.add(path.Join("src", b.Name), p.Language, b.Name, b, []string{})
		if err != nil {
			return Result{}, err
		}
		r.Parts = append(r.Parts, part)
	}
	root, err := s.add("src", p.Language, "", Branch{Name: p.Name, Does: p.Does}, children)
	if err != nil {
		return Result{}, err
	}
	root.Files = append(root.Files, "TREE.md")
	if p.Language == "go" {
		s["go.mod"] = "module project\n\ngo 1.22\n"
		root.Files = append(root.Files, "go.mod")
	}
	r.Parts = append([]Part{root}, r.Parts...)
	r.Choice, err = n.Choose(ctx, q, []string{"Start this tree", "Change the plan"})
	if err != nil || r.Choice == "Change the plan" {
		return r, err
	}
	if r.Choice != "Start this tree" || n.Prepare == nil {
		return Result{}, errors.New("The project could not be started.")
	}
	empty, err := Empty(folder)
	if err != nil {
		return Result{}, err
	}
	if !empty {
		return Result{}, errors.New("The project folder changed. Choose the tree again.")
	}
	r.Files, err = s.write(ctx, folder, "src")
	if err != nil {
		return Result{}, err
	}
	return r, nil
}

// Empty allows an initialized repository with no project files.
func Empty(folder string) (bool, error) {
	entries, err := os.ReadDir(folder)
	for _, e := range entries {
		if e.Name() != ".git" {
			return false, nil
		}
	}
	return true, err
}

// Claim the new folder before writing. Never truncate an existing file.
func (s starter) write(ctx context.Context, folder, head string) ([]string, error) {
	root, err := os.OpenRoot(folder)
	if err != nil {
		return nil, err
	}
	defer root.Close()
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if err := root.Mkdir(head, 0755); err != nil {
		return nil, err
	}
	made := []string{head}
	var files []string
	defer func() {
		if len(files) != len(s) {
			for _, name := range slices.Backward(made) {
				root.Remove(name)
			}
		}
	}()
	for _, name := range slices.Sorted(maps.Keys(s)) {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		dir := path.Dir(name)
		if dir != "." && dir != head && !slices.Contains(made, dir) {
			if err := root.Mkdir(dir, 0755); err != nil {
				return nil, err
			}
			made = append(made, dir)
		}
		f, err := root.OpenFile(name, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0644)
		if err != nil {
			return nil, err
		}
		made = append(made, name)
		_, err = f.WriteString(s[name])
		if closeErr := f.Close(); err == nil {
			err = closeErr
		}
		if err != nil {
			return nil, err
		}
		files = append(files, name)
	}
	return files, nil
}

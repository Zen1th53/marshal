package architecture

import (
	"encoding/json"
	"errors"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"strings"

	"github.com/Zen1th53/marshal/internal/architecture/files"
	"github.com/Zen1th53/marshal/internal/architecture/tree"
)

// TreeState says how the project stands to the tree.
type TreeState struct {
	Empty   bool   // eligible for a plan if requested
	Studied bool   // LastStudy has a result
	Held    bool   // new work is held to the tree; else nothing is told and nothing is checked
	Folder  string // where the tree begins, "." for the project's own folder; "" when not Held
	Choice  string // the button that the user chose, "" before
	Rule    string // rules common to both protocols, "" when not Held
}

// treeKept is what is remembered outside the project.
type treeKept struct {
	Folder, Choice, Language string
	Held, Starting           bool
}

func (p *Project) treeFile(name string) string { return filepath.Join(p.home, "tree", name) }

func load(file string, into any) error {
	data, err := os.ReadFile(file)
	if err != nil {
		return err
	}
	return json.Unmarshal(data, into)
}

func store(file string, v any) error {
	data, err := json.Marshal(v)
	if err != nil {
		return err
	}
	return replace(file, data)
}

// Tree looks at what is remembered, at the names in the project's folder and at one
// card. It reads no code, so it may be asked whenever a project is opened.
func (p *Project) Tree() (TreeState, error) {
	k, err := p.kept()
	if err != nil {
		return TreeState{}, err
	}
	s := TreeState{Held: k.Held, Choice: k.Choice}
	if _, err := os.Stat(p.treeFile("study.json")); err == nil {
		s.Studied = true
	}
	if s.Held {
		s.Folder = k.Folder
		s.Rule = treeRules(k.Folder)
		return s, nil
	}
	s.Empty, err = p.empty()
	return s, err
}

// kept also knows the tree of a project that came from another computer.
func (p *Project) kept() (treeKept, error) {
	var k treeKept
	err := load(p.treeFile("tree.json"), &k)
	if err == nil && !k.Starting {
		return k, nil
	}
	// A damaged record can be reconstructed from the project. Keep real
	// filesystem errors visible so a temporary outage cannot reset a choice.
	var syntax *json.SyntaxError
	var invalid *json.UnmarshalTypeError
	if err != nil && !errors.Is(err, fs.ErrNotExist) && !errors.As(err, &syntax) && !errors.As(err, &invalid) {
		return k, err
	}
	for _, folder := range []string{tree.Root, "."} {
		data, err := files.Read(p.folder, path.Join(folder, tree.CardName))
		if err != nil {
			continue
		}
		if c, err := tree.ReadCard(data); err == nil && c.Address == "" && c.Does != "" && c.Children != nil {
			return treeKept{Folder: folder, Held: true}, nil
		}
	}
	return treeKept{}, nil
}

// empty allows what a new repository comes with.
func (p *Project) empty() (bool, error) {
	entries, err := os.ReadDir(p.folder)
	for _, e := range entries {
		name := strings.ToLower(e.Name())
		if !strings.HasPrefix(name, ".") && (e.IsDir() || !strings.HasPrefix(name, "readme") && !strings.HasPrefix(name, "license")) {
			return false, nil
		}
	}
	return err == nil, err
}

// place of the tree's root for reading a map; the project's folder when it has none.
func (p *Project) treeRoot() (string, error) {
	k, err := p.kept()
	if err != nil || !k.Held {
		return ".", err
	}
	return k.Folder, nil
}

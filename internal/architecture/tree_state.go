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
	Empty   bool   // no code yet: its first request is for PlanTreeWith
	Studied bool   // LastStudy has a result
	Held    bool   // new work is held to the tree; else nothing is told and nothing is checked
	Folder  string // where the tree begins, "." for the project's own folder; "" when not Held
	Choice  string // the button that the user chose, "" before
	Rule    string // what everyone who plans or writes code is told, "" when not Held
}

// treeKept is what is remembered outside the project.
type treeKept struct {
	Folder, Choice, Language string
	Held                     bool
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
		root := "the folder " + k.Folder
		if k.Folder == "." {
			root = "the project's folder"
		}
		s.Rule = "This project is kept as a tree that begins in " + root + ". Fix behavior where it lives. Grow a new feature under the father that fits best, or as a new branch at the root. " +
			"A folder uses only its own children, never one beside or above it. What two branches need is written in each. Leave old code as it is unless you are asked to change it."
		if k.Choice == tree.Growing {
			s.Rule += " To connect a branch, request the missing node.json of its parent even if the parent is the root. Use address for the folder path from the tree root (empty at the root), does for one line about its job, and children for the names of all direct folders with cards, including the new one. Leave old folders without cards out. Only the root and each branch's top card list external packages in imports."
		}
		return s, nil
	}
	s.Empty, err = p.empty()
	return s, err
}

// kept also knows the tree of a project that came from another computer.
func (p *Project) kept() (treeKept, error) {
	var k treeKept
	err := load(p.treeFile("tree.json"), &k)
	if err == nil || !errors.Is(err, fs.ErrNotExist) {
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

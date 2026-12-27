package architecture

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"path"
	"slices"
	"strings"

	"github.com/Zen1th53/marshal/internal/architecture/files"
	"github.com/Zen1th53/marshal/internal/architecture/guard"
	"github.com/Zen1th53/marshal/internal/architecture/links"
	"github.com/Zen1th53/marshal/internal/architecture/tree"
)

// TreeChange is finished work: two commits, and the scope of the order.
type TreeChange struct {
	Folder       string   // of the branch, in the project's folder; "." for all of it
	Named        []string // exact project-relative file paths named in the order
	Base, Result string   // commits
	// BeforeJoin is set when agreed changes elsewhere were added to the work: up to
	// this commit only Folder and Named may change, after it anything.
	BeforeJoin string
}

// TreeCheck reports new findings first. Unclear means only unknowns are new.
type TreeCheck struct {
	Unclear  bool
	First    string        // the first new finding, a sentence with its file and line
	Findings []TreeFinding // the new ones first, then the breaks that were there before
	Limits   []string      // what no reading of imports can tell about the changed files
}

// NeedsRepair reports whether there is a new, definite break to send back.
func (c TreeCheck) NeedsRepair() bool {
	for _, f := range c.Findings {
		if !f.Existing && !f.Unknown {
			return true
		}
	}
	return false
}

// TreeFinding is one break of the tree. From, To and Father are folders, set when it
// is about who uses whom. Father is the only one that may use To.
type TreeFinding struct {
	File              string
	Line              int    // or 0
	Text              string // whole sentences
	Rule, Instead     string
	From, To, Father  string
	Existing, Unknown bool // it was there before; it could not be followed
}

// String is the finding with its place.
func (f TreeFinding) String() string {
	if f.Line > 0 {
		return fmt.Sprintf("%s, line %d: %s", f.File, f.Line, f.Text)
	}
	return f.File + ": " + f.Text
}

// CheckWork holds finished work against the rules of the project's tree. Breaks that
// were there before are marked Existing. It finds nothing in a project that
// is not held to a tree. Nothing of the project is run.
func (p *Project) CheckWork(ctx context.Context, c TreeChange) (TreeCheck, error) {
	state, err := p.Tree()
	if err != nil || !state.Held {
		return TreeCheck{}, err
	}
	if !guard.Valid(c.Folder) {
		return TreeCheck{}, errors.New("The folder of this work is not a folder of the project.")
	}
	worked := c.Result
	if c.BeforeJoin != "" {
		worked = c.BeforeJoin
	}
	var at [3]map[string]treeFile
	for i, commit := range []string{c.Base, worked, c.Result} {
		if i == 2 && c.Result == worked {
			at[2] = at[1]
		} else if at[i], err = p.filesAt(ctx, commit); err != nil {
			return TreeCheck{}, err
		}
	}
	out := checkTree(state, c.Folder, at[0], at[1], at[2], c.Named...)
	beside, err := files.Beside(ctx, p.folder, c.Base, worked)
	if err != nil {
		return TreeCheck{}, err
	}
	for _, file := range beside {
		f := TreeFinding{File: file, Text: "This file was changed, but it lies outside the project's folder."}
		f.Rule, f.Instead = advice(guard.Outside)
		out.Unclear = false
		out.Findings = slices.Insert(out.Findings, 0, f)
		out.First = f.String()
	}
	return out, nil
}

// treeFile is one entry of a snapshot. id changes with the bytes. data is there for
// what has to be read; unread says that it should be but is not.
type treeFile struct {
	id, data string
	mode     fs.FileMode
	unread   bool
}

// readable tells whether the content of a file says something about the tree: code,
// cards, and the settings with which imports are resolved.
func readable(file string) bool {
	switch path.Ext(file) {
	case ".json", ".mod", ".work", ".toml", ".cfg":
		return !files.Hidden(file)
	}
	return followed(file) && !files.Hidden(file)
}

func followed(file string) bool {
	return links.Reads(file) || path.Ext(file) == ".pyi" || strings.HasSuffix(file, ".min.js")
}

func (p *Project) filesAt(ctx context.Context, commit string) (map[string]treeFile, error) {
	list, err := files.Entries(ctx, p.folder, commit)
	if err != nil {
		return nil, err
	}
	out := map[string]treeFile{}
	var asked []files.Entry
	for _, e := range list {
		out[e.Path] = treeFile{id: e.ID, mode: e.Mode}
		if e.Mode.IsRegular() && readable(e.Path) {
			asked = append(asked, e)
		}
	}
	return out, files.ReadEntries(ctx, p.folder, asked, func(file string, data []byte, problem string) {
		f := out[file]
		f.data, f.unread = string(data), problem != ""
		out[file] = f
	})
}

// filesNow is filesAt for the files that the map is drawn from, as they are now.
func filesNow(ctx context.Context, tree *files.Tree) (map[string]treeFile, error) {
	out := map[string]treeFile{}
	var asked []string
	for _, f := range tree.Files {
		out[f.Path] = treeFile{}
		if readable(f.Path) {
			asked = append(asked, f.Path)
		}
	}
	return out, tree.Each(ctx, asked, func(file string, data []byte, problem string) {
		out[file] = treeFile{id: string(data), data: string(data), unread: problem != ""}
	})
}

// foreign is what is no part of the user's tree: installed packages, the folders of
// tools, and data for tests.
func foreign(file string) bool {
	if files.Hidden(file) {
		return true
	}
	for part := range strings.SplitSeq(path.Dir(file), "/") {
		if part != "." && strings.HasPrefix(part, ".") || part == "testdata" {
			return true
		}
	}
	return false
}

func snapshot(all map[string]treeFile) guard.Snapshot {
	s := guard.Snapshot{Files: map[string]guard.File{}}
	data := map[string]string{}
	for name, f := range all {
		s.Files[name] = guard.File{ID: f.id, Data: f.data, Mode: f.mode, Source: files.Source(name), Foreign: foreign(name)}
		if guard.Valid(name) && f.mode.IsRegular() {
			data[name] = f.data
		}
		if f.unread && !foreign(name) {
			s.Uses = append(s.Uses, guard.Use{File: name, Name: "content"})
		}
	}
	links.Imports(data, func(file string, line int, name, folder, external string) {
		s.Uses = append(s.Uses, guard.Use{File: file, Line: line, Name: name, Folder: folder, External: external})
	})
	return s
}

func checkTree(state TreeState, reserved string, before, worked, after map[string]treeFile, named ...string) TreeCheck {
	var out TreeCheck
	was, is := snapshot(before), snapshot(after)
	did := is
	if c := after; len(worked) != len(c) || !sameFiles(worked, c) {
		did = snapshot(worked)
	}
	out.Findings = treeFindings(guard.Check(state.Folder, reserved, was, did, is, state.Choice == tree.Growing, named...))
	for _, f := range out.Findings {
		if f.Existing {
			break // the new ones come first
		}
		if out.First == "" {
			out.First = f.String()
		}
		out.Unclear = out.Unclear || f.Unknown
	}
	out.Unclear = out.Unclear && !out.NeedsRepair()
	out.Limits = limits(after, func(file string) bool {
		b, ok := before[file]
		return !ok || b.id != after[file].id
	})
	return out
}

func sameFiles(a, b map[string]treeFile) bool {
	for name, f := range a {
		if g, ok := b[name]; !ok || f != g {
			return false
		}
	}
	return true
}

func treeFindings(all []guard.Finding) []TreeFinding {
	var out []TreeFinding
	for _, f := range all {
		rule, instead := advice(f.Kind)
		out = append(out, TreeFinding{Rule: rule, Instead: instead, File: f.File, Line: f.Line, Text: f.Text, From: f.From, To: f.To, Father: f.Father, Existing: f.Existing, Unknown: f.Kind == guard.Unknown})
	}
	return out
}

// limits says what the imports of these files cannot tell. It is said beside the
// result separately from findings.
func limits(all map[string]treeFile, asked func(string) bool) []string {
	var endings []string
	components := false
	for name := range all {
		if foreign(name) || !asked(name) {
			continue
		}
		ending := path.Ext(name)
		components = components || ending == ".vue" || ending == ".svelte"
		if files.Source(name) && !followed(name) && !links.UsesNothing(name) && !slices.Contains(endings, ending) {
			endings = append(endings, ending)
		}
	}
	slices.Sort(endings)
	var out []string
	if len(endings) > 0 {
		out = append(out, "Could not check what these kinds of files use: "+strings.Join(endings, ", ")+".")
	}
	if components {
		out = append(out, "In Vue and Svelte components only the scripts are checked, not what the build adds to them.")
	}
	return out
}

func advice(kind string) (rule, instead string) {
	switch kind {
	case guard.Sideways, guard.Upward:
		return "A folder may use only its direct children.", "Keep a local copy of what you need or ask the common parent to pass it in."
	case guard.Skipped:
		return "Only the direct parent may call this folder.", "Call through the intervening child."
	case guard.Boundary:
		return "Project links stay inside the tree.", "Move the needed code into your branch."
	case guard.External:
		return "The branch head or root must list its external packages.", "Add the package to imports on the indicated card or remove the dependency."
	case guard.Outside:
		return "Changes stay in the assigned folder and the files named in the order.", "Leave this file unchanged and report any edits needed here."
	case guard.Placement:
		return "Each file needs one valid address in the tree.", "Put the file itself at a valid path inside the tree."
	case guard.Unknown:
		return "The dependency could not be verified.", "Explain what this file loads for the user's review."
	default:
		return "Each tree folder needs a card that matches its contents.", "Correct the card's address, one-line description and child list. Keep package lists on branch heads or the root."
	}
}

package conform

import (
	"fmt"
	"path"
	"slices"
	"strings"
)

// Input is the accepted map and the code to hold against it.
type Input struct {
	Exact  bool
	Split  bool // the map draws the uses inside a Go package that several parts have
	Parts  []Part
	Lines  []Line
	Files  []File
	Uses   []Use
	Unread []Finding // files whose uses are not all known: File, At and Text
}

// Part names its own files.
type Part struct {
	ID, Name, Parent string
	Files            []string
}

// Line says that one part may use another.
type Line struct {
	ID, From, To string
	Stated       bool // never visible in the code
	Package      bool // a use inside one Go package, no import
}

// File is a file of the project.
type File struct {
	Path   string
	Source bool
	Other  bool // code in a language of which the uses are not read
}

// Use is one use between two files.
type Use struct {
	From string
	Line int
	Name string
	To   []string

	Package bool // between files of one Go package
}

// Finding is one plain sentence about a place.
type Finding struct {
	Part, Line string // ids; one of them may be set
	File       string
	At         int // a line of the file, or 0
	Text       string
	Unknown    bool   // this could not be checked; it is no difference
	Key        string // the same for the same thing in another comparison, whatever its line
}

// Compare says where the code and the map differ.
func Compare(in Input) []Finding {
	var out []Finding
	parent, names, owner := map[string]string{}, map[string]string{}, map[string]string{}
	exists := map[string]bool{}
	for _, f := range in.Files {
		exists[f.Path] = true
	}
	full := map[string]bool{}
	for _, p := range in.Parts {
		parent[p.ID], names[p.ID] = p.Parent, p.Name
	}
	within := func(id string) []string { // the part and everything it lies in
		var chain []string
		for ; id != ""; id = parent[id] {
			chain = append(chain, id)
		}
		return chain
	}
	for _, p := range in.Parts {
		for _, f := range p.Files {
			owner[f] = p.ID
			if exists[f] {
				for _, id := range within(p.ID) {
					full[id] = true
				}
			}
		}
	}
	for _, p := range in.Parts {
		if !full[p.ID] {
			out = append(out, Finding{Key: "empty " + p.ID, Part: p.ID, Text: fmt.Sprintf("The part %q has no files any more.", p.Name)})
			continue
		}
		for _, f := range p.Files {
			if !exists[f] {
				out = append(out, Finding{Key: "gone " + f, Part: p.ID, File: f, Text: fmt.Sprintf("%s is on the map in %q, but it is no longer in the project.", f, p.Name)})
			}
		}
	}
	others := map[string]int{}
	otherIn := map[string]bool{}
	for _, f := range in.Files {
		if !f.Source {
			continue
		}
		id := owner[f.Path]
		if id == "" {
			out = append(out, Finding{Key: "free " + f.Path, File: f.Path, Text: f.Path + " is in no part of the map."})
		}
		if f.Other {
			others[strings.TrimPrefix(strings.ToLower(path.Ext(f.Path)), ".")]++
			for _, up := range within(id) {
				otherIn[up] = true
			}
		}
	}

	drawn, inside := map[[2]string]string{}, map[[2]string]string{}
	strict := map[string]bool{}
	for _, l := range in.Lines {
		if l.Package {
			inside[[2]string{l.From, l.To}] = l.ID
			continue
		}
		drawn[[2]string{l.From, l.To}] = l.ID
		strict[l.ID] = !l.Stated && (in.Exact || slices.Contains(within(l.From), l.To) || slices.Contains(within(l.To), l.From))
	}
	// allowed names the lines that let one part use another: drawn between them or
	// between parts that they lie in.
	allowed := func(from, to string) ([]string, bool) {
		if from == to {
			return nil, true
		}
		var ids []string
		for _, a := range within(from) {
			for _, b := range within(to) {
				// Only statements and older group links cover descendants.
				if id := drawn[[2]string{a, b}]; id != "" && (!strict[id] || (a == from && b == to)) {
					ids = append(ids, id)
				}
			}
		}
		return ids, len(ids) > 0
	}
	used, said := map[string]bool{}, map[string]bool{}
	for _, u := range in.Uses {
		if u.Package && !in.Split {
			continue // a map from before says nothing about these
		}
		from := owner[u.From]
		for _, f := range u.To {
			id := owner[f]
			if from == "" || id == "" {
				// This file is already reported above.
				continue
			}
			lines, ok := allowed(from, id)
			where, key := "", "uses "+id+" "+u.From
			if u.Package && from != id { // an import between them is something else
				line := inside[[2]string{from, id}]
				lines, ok = []string{line}, line != ""
				where, key = " inside one package", "inside "+key
			}
			for _, l := range lines {
				used[l] = true
			}
			if !ok && !said[key] {
				said[key] = true
				out = append(out, Finding{Key: key, Part: from, File: u.From, At: u.Line,
					Text: fmt.Sprintf("%q uses %q%s (%s, line %d: %s), but the map has no such line.", names[from], names[id], where, u.From, u.Line, u.Name)})
			}
		}
	}
	unreadIn := map[string]bool{}
	for _, f := range in.Unread {
		for _, id := range within(owner[f.File]) {
			unreadIn[id] = true
		}
	}
	for _, l := range in.Lines {
		if !l.Stated && !used[l.ID] && full[l.From] && full[l.To] && !otherIn[l.From] && !unreadIn[l.From] {
			where := ""
			if l.Package {
				where = " inside one package"
			}
			out = append(out, Finding{Key: "unused " + l.ID, Line: l.ID, Text: fmt.Sprintf("The map says that %q uses %q%s, but the code does not show it.", names[l.From], names[l.To], where)})
		}
	}
	for _, f := range in.Unread {
		out = append(out, Finding{Key: "unread " + f.File, Part: owner[f.File], File: f.File, At: f.At, Text: f.Text, Unknown: true})
	}
	if len(others) > 0 {
		var kinds []string
		total := 0
		for kind, n := range others {
			kinds, total = append(kinds, kind), total+n
		}
		slices.Sort(kinds)
		out = append(out, Finding{Key: "other", Unknown: true, Text: fmt.Sprintf("What %d files in other languages use was not checked (%s); that is read in Go, JavaScript, TypeScript, Vue, Svelte and Python only.", total, strings.Join(kinds, ", "))})
	}
	return out
}

package tree

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"path"
	"slices"
	"strings"
)

// Reading is a provisional hierarchy, independent of any accepted map.
type Reading struct {
	Parts           []Part
	Breaks, Unknown []Finding
}

type Finding struct {
	File           string
	Line           int
	Target, Reason string
}

type Use struct {
	From string
	Line int
	Name string
	To   []string
}

func parent(file string) string {
	dir := path.Dir(file)
	if dir == "." {
		return ""
	}
	return dir
}

// Inspect takes physical folders, including empty ones, and resolved uses.
func Inspect(folders, files []string, uses []Use, unknown []Finding) Reading {
	r := Reading{Unknown: unknown}
	owners := map[string][]string{}
	for _, file := range files {
		dir := parent(file)
		owners[dir] = append(owners[dir], file)
	}
	for _, dir := range folders {
		p := Part{ID: partID(dir), Address: dir, Name: path.Base(dir), Files: owners[dir]}
		if dir == "" {
			p.Name = "Project"
		} else {
			p.Parent = partID(parent(dir))
		}
		r.Parts = append(r.Parts, p)
	}
	for _, u := range uses {
		from := parent(u.From)
		for _, target := range u.To {
			to := parent(target)
			if to == from || parent(to) == from {
				continue
			}
			reason := "sideways"
			switch {
			case to == "" || strings.HasPrefix(from, to+"/"):
				reason = "upward"
			case from == "" || strings.HasPrefix(to, from+"/"):
				reason = "skipped level"
			}
			r.Breaks = append(r.Breaks, Finding{u.From, u.Line, target, reason})
		}
	}
	return r
}

func (r Reading) report() string {
	var b strings.Builder
	fmt.Fprintf(&b, "Tree breaks found — %d", len(r.Breaks))
	for _, f := range r.Breaks {
		fmt.Fprintf(&b, "\n%s:%d — %s link to %s", f.File, f.Line, f.Reason, f.Target)
	}
	if len(r.Unknown) > 0 {
		b.WriteString("\nCould not check")
		for _, f := range r.Unknown {
			fmt.Fprintf(&b, "\n%s", f.File)
			if f.Line > 0 {
				fmt.Fprintf(&b, ":%d", f.Line)
			}
			fmt.Fprintf(&b, " — %s", f.Reason)
		}
	}
	return b.String()
}

// Growth names an existing parent (empty for a fresh head) and an optional
// connection for the joiner. The old file is never edited here.
type Growth struct {
	Parent, Language     string
	Branch               Branch
	JoinFile, JoinChange string
}

// Existing offers the first reading without changing the old project.
func Existing(ctx context.Context, folder, feature string, before Reading, n Needs) (Result, error) {
	if n.Choose == nil {
		return Result{}, errors.New("The branch choices are unavailable.")
	}
	q := "Grow a branch for this feature? Existing files will stay as they are."
	choices := []string{"Show tree breaks", "Grow a branch", "Leave as it is"}
	choice, err := n.Choose(ctx, q, choices)
	if err == nil && choice == choices[0] {
		choice, err = n.Choose(ctx, before.report(), choices[1:])
	}
	r := Result{Choice: choice, Before: before}
	if err != nil || choice == choices[2] {
		return r, err
	}
	if choice != choices[1] || n.Suggest == nil {
		return r, errors.New("The new branch could not be placed.")
	}
	g, err := n.Suggest(ctx, feature, before)
	if err != nil {
		return r, err
	}
	found, entry := false, false
	for _, p := range before.Parts {
		found = found || p.Address == g.Parent
		entry = entry || slices.Contains(p.Files, g.JoinFile)
	}
	if !found || !g.Branch.valid() || (g.Parent != "" && !fs.ValidPath(g.Parent)) {
		return r, errors.New("Choose an existing parent and a new branch name.")
	}
	r.Head = path.Join(g.Parent, g.Branch.Name)
	s := starter{}
	part, err := s.add(r.Head, g.Language, r.Head, g.Branch, []string{})
	if err != nil {
		return r, err
	}
	r.Parts = []Part{part}
	r.Note = "The new branch is separate. Existing files are unchanged."
	if g.JoinFile != "" {
		if !entry || !oneLine(g.JoinChange) {
			return r, errors.New("The connection needs an existing file and an exact change.")
		}
		answer, err := n.Choose(ctx, g.JoinFile+" — "+g.JoinChange, []string{"Connect the branch", "Keep separate"})
		if err != nil {
			return r, err
		}
		switch answer {
		case "Keep separate":
		case "Connect the branch":
			r.JoinFile, r.JoinChange = g.JoinFile, g.JoinChange
			r.Note = "The branch is ready for the requested connection."
		default:
			return r, errors.New("Choose how to connect the branch.")
		}
	}
	r.Files, err = s.write(ctx, folder, r.Head)
	return r, err
}

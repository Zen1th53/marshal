package architecture

import (
	"context"
	"errors"
	"fmt"
	"path"
	"strings"

	"github.com/Zen1th53/marshal/internal/architecture/lookup"
	"github.com/Zen1th53/marshal/internal/architecture/tell"
)

// mapTools tell an engine about the map. They only read, and change nothing that the user sees.
func (p *Project) mapTools() []lookup.Tool {
	part := lookup.Argument{Name: "part", About: "A part's id or name"}
	paged := []lookup.Argument{{Name: "offset", About: "Where the page begins", Number: true}, {Name: "max_records", About: "Lines on a page, at most 200", Number: true}}
	with := func(own ...lookup.Argument) []lookup.Argument { return append(own, paged...) }
	return append([]lookup.Tool{
		{Name: "project_map", About: "The project's architecture as the user accepted it: its parts, what they do and which uses which. With a part, everything about it; with a path, the part that a file belongs to.",
			Arguments: with(part, lookup.Argument{Name: "path", About: "A file, relative to the project folder"},
				lookup.Argument{Name: "revision", About: "Another revision of the map than the accepted one", Number: true}),
			Run: p.tellMap},
		{Name: "project_map_history", About: "The revisions of the map, the newest first, with what changed in each.", Arguments: with(part), Run: p.tellHistory},
		{Name: "project_map_check", About: "Where the code departs from the accepted map.",
			Arguments: with(lookup.Argument{Name: "commit", About: "A commit; without it, the files as they are now"}), Run: p.tellCheck},
	}, p.treeTools()...)
}

func (p *Project) tellMap(_ context.Context, c lookup.Call) (string, error) {
	revision := c.Number("revision")
	if p.bound != nil {
		if revision != 0 && revision != p.bound.Revision {
			return "", ErrPlaceChanged
		}
		revision = p.bound.Revision
	}
	if revision == 0 {
		r, err := p.book.Newest(true)
		if errors.Is(err, ErrNoMap) {
			r, err = p.book.Newest(false)
		}
		if errors.Is(err, ErrNoMap) {
			return "", errors.New("there is no map of this project yet; the user can have one drawn on the Architecture page")
		}
		if err != nil {
			return "", err
		}
		revision = r.Number
	}
	kept, err := p.MapAt(revision)
	if err != nil {
		return "", err
	}
	m := told(kept)
	chosen, _ := p.builders.All() // without them the rest still helps
	for i, x := range m.Parts {
		b := chosen[x.ID]
		m.Parts[i].Builder = strings.Join(strings.Fields(b.Engine+" "+b.Model+" "+b.Effort), " ")
	}
	head := tell.Head(m)
	page := func(lines []string) (string, error) {
		return tell.Page(head, lines, c.Number("offset"), c.Number("max_records")), nil
	}
	id := ""
	if file := c.Text("path"); file != "" {
		if id = tell.Owner(m, path.Clean(file)); id == "" {
			return head + "\n" + file + " belongs to no part of this map.\n", nil
		}
	} else if name := c.Text("part"); name != "" {
		if id, err = tell.Find(m, name); err != nil {
			return "", err
		}
	}
	if id == "" {
		return page(tell.Whole(m))
	}
	// They are known for the newest map only. Without them the rest still helps.
	if newest, err := p.Map(); err == nil && newest.Revision == revision {
		all, _ := p.Functions()
		for i := range m.Parts {
			if m.Parts[i].ID == id {
				for _, f := range all[id] {
					m.Parts[i].Functions = append(m.Parts[i].Functions, fmt.Sprintf("function %s: %s", f.Title, f.Status))
				}
			}
		}
	}
	return page(tell.One(m, id))
}

func (p *Project) tellHistory(_ context.Context, c lookup.Call) (string, error) {
	all, err := p.book.All()
	if err != nil {
		return "", err
	}
	if len(all) == 0 {
		return "There is no map of this project yet.\n", nil
	}
	part := c.Text("part")
	var lines []string
	for i, r := range all {
		now := told(outward(r))
		id := part
		if part != "" {
			// A part that went is still known by its id.
			if found, err := tell.Find(now, part); err == nil {
				id = found
			}
		}
		lines = append(lines, fmt.Sprintf("%s Made %s. %s", tell.Head(now), now.Made, strings.TrimSpace(r.Why)))
		if i+1 < len(all) {
			for _, x := range tell.Changed(told(outward(all[i+1])), now, id) {
				lines = append(lines, "  "+x)
			}
		}
	}
	return tell.Page("The map's revisions, the newest first.", lines, c.Number("offset"), c.Number("max_records")), nil
}

func (p *Project) tellCheck(ctx context.Context, c lookup.Call) (string, error) {
	if p.bound != nil {
		accepted, err := p.accepted()
		if err != nil || accepted.Number != p.bound.Revision || accepted.Digest != p.bound.Digest || c.Text("commit") != "" && c.Text("commit") != p.bound.Base {
			return "", ErrPlaceChanged
		}
	}
	now, _, err := p.check(ctx, c.Text("commit"))
	if err != nil {
		return "", err
	}
	r := report(now.of.Number, now.made, now.found)
	head := fmt.Sprintf("The code departs from revision %d of the map:", r.Revision)
	if r.Matches {
		head = fmt.Sprintf("The code matches revision %d of the map.", r.Revision)
		if len(r.Findings) > 0 {
			head += " This could not be checked:"
		}
	}
	var lines []string
	for _, f := range r.Findings {
		line := f.Text
		if f.File != "" {
			line = f.File + ": " + line
			if f.At > 0 {
				line = fmt.Sprintf("%s:%d: %s", f.File, f.At, f.Text)
			}
		}
		if f.Unknown && !r.Matches {
			line += " (not checked)"
		}
		lines = append(lines, line)
	}
	return tell.Page(head, lines, c.Number("offset"), c.Number("max_records")), nil
}

func told(m Map) tell.Map {
	out := tell.Map{Title: m.Title, Revision: m.Revision, Accepted: m.Accepted, Made: m.Made.Format("2006-01-02 15:04")}
	for _, x := range m.Parts {
		out.Parts = append(out.Parts, tell.Part{ID: x.ID, Name: x.Name, Does: x.Does, Parent: x.Parent, Files: x.Files})
	}
	for _, x := range m.Lines {
		out.Lines = append(out.Lines, tell.Line{From: x.From, To: x.To, Label: x.Label, Stated: x.Stated})
	}
	return out
}

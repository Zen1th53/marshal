package architecture

import (
	"context"
	"errors"
	"path/filepath"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/Zen1th53/marshal/internal/architecture/earlier"
	"github.com/Zen1th53/marshal/internal/architecture/files"
	"github.com/Zen1th53/marshal/internal/architecture/revisions"
)

// EarlierMap is the map that the user accepted in an earlier Marshal.
type EarlierMap struct {
	Purpose  string // what the project is for
	Accepted time.Time
	Parts    []EarlierPart
	Lines    []EarlierLine
	Rules    []string // what must stay true, and what must not be done
}

// EarlierPart is a piece of the project.
type EarlierPart struct {
	ID     string
	Does   string
	Parent string   // or ""
	Paths  []string // a file, a folder with all that is in it, or "folder/*"
}

// EarlierLine says that one part uses another.
type EarlierLine struct {
	From, To string
	Label    string
	Stated   bool // somebody said so
	Planned  bool // it was not in the code yet
}

// TakeEarlier makes the first revision out of the map that the user accepted in an
// earlier Marshal. It stays accepted: where the project has changed since then,
// Conform says so. Its purpose and rules, and the parts that are gone, stand in the
// reason of that revision; nobody holds the code to the rules. taken is false when
// there is a map already, or when nothing of the earlier one is left in the project.
// It lists the project's files, so it belongs to the first look at the map, not to
// the opening of a project.
func (p *Project) TakeEarlier(ctx context.Context, m EarlierMap) (taken bool, err error) {
	if _, err := p.book.Newest(false); !errors.Is(err, ErrNoMap) {
		return false, err
	}
	tree, err := files.Folder(ctx, p.folder)
	if err != nil {
		return false, err
	}
	var in earlier.Map
	for _, x := range m.Parts {
		in.Parts = append(in.Parts, earlier.Part{ID: x.ID, Does: x.Does, Parent: x.Parent, Paths: x.Paths})
	}
	for _, x := range m.Lines {
		in.Lines = append(in.Lines, earlier.Line{From: x.From, To: x.To, Label: x.Label, Stated: x.Stated || x.Planned})
	}
	var paths []string
	for _, f := range tree.Files {
		paths = append(paths, f.Path)
	}
	turned := earlier.Turn(in, paths)
	if len(turned.Parts) == 0 {
		return false, nil
	}
	purpose := "" // when it is not the title
	out := revisions.Map{Title: strings.TrimSpace(m.Purpose)}
	if out.Title == "" || utf8.RuneCountInString(out.Title) > 80 || strings.Contains(out.Title, "\n") {
		out.Title, purpose = filepath.Base(p.folder), m.Purpose
	}
	for _, x := range turned.Parts {
		out.Parts = append(out.Parts, revisions.Part{ID: x.ID, Name: x.Name, Does: x.Does, Parent: x.Parent, Files: x.Paths})
	}
	for _, x := range turned.Lines {
		out.Lines = append(out.Lines, revisions.Line{ID: x.ID, From: x.From, To: x.To, Label: x.Label, Stated: x.Stated})
	}
	r, err := p.book.Save(out, 0, earlier.Why(m.Accepted, purpose, m.Rules, turned.Left), revisions.By{})
	if errors.Is(err, ErrMapChanged) {
		return false, nil // another window was faster
	}
	if err != nil {
		return false, err
	}
	return true, p.book.Accept(r.Number, r.Digest)
}

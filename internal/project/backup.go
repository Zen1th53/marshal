package project

import (
	"context"
	"errors"
	"fmt"
	"io"
	"path/filepath"
	"time"

	"github.com/Zen1th53/marshal/internal/project/backup"
)

// Copy is a saved copy of what Marshal keeps for a project: its records, its
// journal and the places that were named. It holds nothing of the user's folder.
type Copy struct {
	ID     string // for the functions below; never show it
	Made   time.Time
	Folder string // the project's folder at that time
	Name   string // the folder's own name
	Same   bool   // of this project, or of the same folder
	Safety bool   // made by itself, just before another copy was brought back
	Size   int64  // bytes
}

var (
	// ErrCopyDamaged refuses a copy that is not whole.
	ErrCopyDamaged = backup.ErrDamaged
	// ErrOpenElsewhere refuses to replace what another Marshal is using.
	ErrOpenElsewhere = errors.New("another Marshal has this project open; close it first")
)

// SaveCopy saves a copy. No place is in it by itself, because some are
// large or made anew at any time: places says which ones belong into the copy,
// as "architecture" or, for a folder in it, "architecture/map". A last name with
// a dot is a single file: "architecture/map.json". All are written in small
// letters. One that is not there is no error; the copy remembers that. A file that changes meanwhile can make the saving fail.
func (p *Project) SaveCopy(places ...string) (Copy, error) {
	c, err := p.copies.Save(p.home, backup.Manifest{Project: p.ID, Folder: p.Folder, Places: places})
	if err != nil {
		return Copy{}, err
	}
	return p.outwardCopy(c), nil
}

// Copies lists the copies of all projects of this user, the newest first, and
// says how many cannot be read. A folder that was moved, or whose saved state
// was lost, may be another project now: its copies are there without Same.
func (p *Project) Copies() (all []Copy, unreadable int, err error) {
	found, unreadable, err := p.copies.List()
	for _, c := range found {
		all = append(all, p.outwardCopy(c))
	}
	return all, unreadable, err
}

// lookAgain is how often CopiesChanged looks.
const lookAgain = 2 * time.Second

// CopiesChanged sends a signal each time when Copies has another answer than before: a
// copy was saved, added or removed, also in another window or by another Marshal. Each
// window takes a channel of its own, and calls Copies after that, so that it misses
// none. Signals that are not taken become one. It is closed when ctx ends.
func (p *Project) CopiesChanged(ctx context.Context) <-chan struct{} {
	return p.copies.Changed(ctx, lookAgain)
}

// CheckCopy reads a copy through. ErrCopyDamaged says that it is not whole.
func (p *Project) CheckCopy(id string) error { return p.copies.Check(id) }

// RestoreCopy replaces the records, and the places that are in the copy, by
// those of the copy. A place that was named for the copy and was not there then
// is gone afterwards. A damaged copy is refused before anything is touched, and
// what is there now is first saved as a copy, which is returned. The journal
// stays; a missing one is brought back.
//
// Nothing may use the project meanwhile. Another Marshal that has entered is
// seen and refuses it; this program must have no answer and no work running,
// and must open everything of the project anew afterwards.
func (p *Project) RestoreCopy(id string) (before Copy, err error) {
	running, err := p.Running()
	if err != nil {
		return Copy{}, err
	}
	for _, r := range running {
		if r.Same && !r.Self {
			return Copy{}, ErrOpenElsewhere
		}
	}
	saved, err := p.copies.Restore(id, p.home, backup.Manifest{Project: p.ID, Folder: p.Folder})
	if saved.ID != "" {
		before = p.outwardCopy(saved)
	}
	if err != nil {
		return before, err
	}
	_ = p.Log(Line{Kind: "copy", Text: "A saved copy of the project's data was brought back."})
	return before, nil
}

// OpenCopy gives a copy as one file, to keep it on another disk or computer.
func (p *Project) OpenCopy(id string) (io.ReadCloser, error) {
	f, err := p.copies.Open(id)
	if err != nil {
		return nil, fmt.Errorf("the copy cannot be opened: %w", err)
	}
	return f, nil
}

// TakeCopy adds a copy that OpenCopy gave, on this computer or another one. It
// only puts it into the list; a damaged one is refused.
func (p *Project) TakeCopy(from io.Reader) (Copy, error) {
	c, err := p.copies.Take(from)
	if err != nil {
		return Copy{}, err
	}
	return p.outwardCopy(c), nil
}

// RemoveCopy removes a copy. Removing one that is not there is no error.
func (p *Project) RemoveCopy(id string) error {
	if err := p.copies.Remove(id); err != nil {
		return fmt.Errorf("the copy cannot be removed: %w", err)
	}
	return nil
}

func (p *Project) outwardCopy(c backup.Copy) Copy {
	return Copy{
		ID: c.ID, Made: c.Made, Folder: c.Folder, Name: filepath.Base(c.Folder), Size: c.Size, Safety: c.Safety,
		Same: c.Project == p.ID || c.Folder == p.Folder,
	}
}

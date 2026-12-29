package project

import (
	"context"
	"errors"
	"io"
	"path/filepath"
	"time"

	"github.com/Zen1th53/marshal/internal/project/backup"
	"github.com/Zen1th53/marshal/internal/project/logs"
	"github.com/Zen1th53/marshal/internal/project/running"
	"github.com/Zen1th53/marshal/internal/project/state"
)

// Copy is a saved copy of what Marshal keeps for a project: its records, its
// journal and the places that were named. It holds nothing of the user's folder.
type Copy struct {
	ID     string // for the functions below; never show it
	Made   time.Time
	Name   string // of the project's folder at that time
	Same   bool   // of this project, or of the same folder
	Safety bool   // made by itself, just before another copy was brought back
	Size   int64  // bytes

	Taken   int       // how many records CleanCopies has taken out of it
	TakenAt time.Time // the last time, also when only names in its journal went; zero when it never did
}

// Stay names a kind of record that outlasts the restore of a copy. Each one that is
// here now is here afterwards too, unless the copy has a later one with the same key.
type Stay struct {
	Kind string
	// Removes is a kind, or "". A record of it that is gone now, while one of Kind with
	// the same key says so, does not come back from the copy.
	Removes string
	// Within is asked for the bytes of a record of the kind Removes that is no longer here
	// and that nothing says anything about. It names the key of another record of the kind
	// that took this one's words over, or "". When that one is gone, so are these words. It
	// may be nil.
	Within func(record []byte) string
	// Tells is asked for the bytes of a record of Kind, here and in a copy: whether it says
	// words that one written now does not say any more, such as a title. One in a copy that
	// does goes too, when the record of the kind Removes is gone here and what says so here
	// does not tell. It counts only together with Removes, and may be nil.
	Tells func(record []byte) bool
	// Lines is asked for a line of the journal that has something in Here: whether that has
	// to go. The line itself stays, with its time, kind and text. It may be nil.
	Lines func(Line) bool
}

var (
	// ErrCopyDamaged refuses a copy that is not whole.
	ErrCopyDamaged = backup.ErrDamaged
	// ErrOpenElsewhere refuses to replace what another Marshal is using.
	ErrOpenElsewhere = errors.New("Another Marshal already has this project open.")
)

// SaveCopy saves a copy. No place is in it by itself, because some are
// large or made anew at any time: places says which ones belong into the copy,
// as "architecture" or, for a folder in it, "architecture/map". A last name with
// a dot is a single file: "architecture/map.json". All are written in small
// letters. One that is not there is no error; the copy remembers that. A file that changes meanwhile can make the saving fail.
func (p *Project) SaveCopy(places ...string) (Copy, error) {
	release, err := p.access(true)
	if err != nil {
		return Copy{}, err
	}
	defer release()
	written, err := p.writeCopies()
	if err != nil {
		return Copy{}, err
	}
	defer written()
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
// copy was saved, added, cleaned or removed. What is done through this Project is told at once,
// what another Marshal does within two seconds. Each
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
// What stays names the records that outlast this, such as what the user has forgotten
// since the copy was made: forgetting is not undone by an older copy. Titles and names that
// have to go, as Tells and Lines say, are not brought back either.
//
// Stop work first and keep the Presence through restore and restart.
// Reopen project data before accepting work again.
func (p *Project) RestoreCopy(id string, stays ...Stay) (before Copy, err error) {
	p.life.Lock()
	defer p.life.Unlock()
	if p.owner == nil {
		release, err := p.claim()
		if err != nil {
			return Copy{}, err
		}
		defer release()
		if p.closed {
			return Copy{}, errors.New("Reopen this project before restoring a copy.")
		}
	}
	unlock, err := running.Lock(filepath.Join(p.home, "data.lock"), false)
	if err != nil {
		return Copy{}, errors.New("Marshal could not lock the project data for restore.")
	}
	defer unlock()
	if err := p.undoRestore(); err != nil {
		return Copy{}, err
	}
	live, err := p.Running()
	if err != nil {
		return Copy{}, err
	}
	for _, r := range live {
		if r.Same && !r.Self {
			return Copy{}, ErrOpenElsewhere
		}
	}
	written, err := p.writeCopies()
	if err != nil {
		return Copy{}, err
	}
	defer written()
	out, err := p.outNow(stays) // before what stays is taken along
	if err != nil {
		return Copy{}, err
	}
	saved, err := p.copies.Restore(id, p.home, backup.Manifest{Project: p.ID, Folder: p.Folder}, state.ValidRecord, func(records string) error {
		// First, because a trace that goes out of the copy needs the one from here in its place.
		if err := backup.CleanUnpacked(records, out); err != nil {
			return err
		}
		for _, s := range stays {
			if err := p.records.Stay(state.Store{Dir: records}, s.Kind, s.Removes); err != nil {
				return err
			}
		}
		return nil
	})
	if saved.ID != "" {
		before = p.outwardCopy(saved)
	}
	if err != nil {
		return before, err
	}
	_ = p.journal.Append(logs.Line{Time: time.Now().UTC(), Kind: "copy", Text: "A saved copy of the project's data was brought back."})
	return before, nil
}

// OpenCopy gives a copy as one file, to keep it on another disk or computer.
func (p *Project) OpenCopy(id string) (io.ReadCloser, error) {
	f, err := p.copies.Open(id)
	if err != nil {
		return nil, errors.New("Marshal could not open the copy.")
	}
	return f, nil
}

// TakeCopy adds a copy that OpenCopy gave, on this computer or another one. It
// only puts it into the list; a damaged one is refused.
func (p *Project) TakeCopy(from io.Reader) (Copy, error) {
	written, err := p.writeCopies()
	if err != nil {
		return Copy{}, err
	}
	defer written()
	c, err := p.copies.Take(from)
	if err != nil {
		return Copy{}, err
	}
	return p.outwardCopy(c), nil
}

// RemoveCopy removes a copy. Removing one that is not there is no error.
func (p *Project) RemoveCopy(id string) error {
	if err := p.copies.Remove(id); err != nil {
		return errors.New("Marshal could not remove the copy.")
	}
	return nil
}

func (p *Project) outwardCopy(c backup.Copy) Copy {
	out := Copy{
		ID: c.ID, Made: c.Made, Name: filepath.Base(c.Folder), Size: c.Size, Safety: c.Safety,
		Same: p.same(c.Manifest),
	}
	for _, t := range c.Taken {
		out.Taken += t.Count
		out.TakenAt = t.At
	}
	return out
}

func (p *Project) same(m backup.Manifest) bool { return m.Project == p.ID || m.Folder == p.Folder }

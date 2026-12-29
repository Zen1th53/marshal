package project

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"time"

	"github.com/Zen1th53/marshal/internal/project/backup"
	"github.com/Zen1th53/marshal/internal/project/logs"
	"github.com/Zen1th53/marshal/internal/project/running"
	"github.com/Zen1th53/marshal/internal/project/state"
)

// Cleaned is what CleanCopies did.
type Cleaned struct {
	Copies  int // those from which something was taken now
	Folders int // the same for what cut-off restores of earlier versions left
	Left    []LeftCopy
}

// LeftCopy is a copy, or what is left of one, that could not be cleaned.
type LeftCopy struct {
	ID    string    // as in Copy; "" for what is not in the list of the copies
	Made  time.Time // zero when that is not known
	Name  string    // of the project's folder, without ID that of the journal here; "" when that is not known
	Why   string    // one sentence for the user
	Holds bool      // something that is gone is still in it; otherwise nobody could look
}

// CleanCopies takes what is gone out of the saved copies too: every record of a kind
// Removes that is not here any more while one of Kind says so. So no copy of this project
// has its bytes, and none brings it back. A record of Kind there goes too when it still says
// what Tells asks for and the one here does not. What Lines asks for goes out of the journal
// of each copy, and out of the project's own. All else in a copy stays as it is, and the copy
// says how many records went and when. A copy of another project that is kept here is not
// touched, nor one that cannot be read or written; those are in Left when they have
// something that is gone, or when nobody can tell. What only the journal of another project
// names is not looked for. A copy is also in Left when a record there still tells and has to
// stay, because the one here is damaged or tells too, or there is none. A line of a journal that cannot be read
// stays as it is.
//
// Call it after such a record was deleted, and once after Enter: it then finishes what was
// cut off, and tries again what could not be done before. It can take seconds, so call it
// beside other work. With an error, what it returns is right for what it had come to. One
// call waits for the other.
func (p *Project) CleanCopies(ctx context.Context, stays ...Stay) (did Cleaned, err error) {
	p.cleaning.Lock()
	defer p.cleaning.Unlock()
	release, err := p.access(true) // whoever left the project does not clean any more
	if err != nil {
		return Cleaned{}, err
	}
	left, bad := p.copiesWritten(ctx, func() { did.Left = p.cleanJournal(stays) })
	out, err := p.outNow(stays)
	release()
	if err != nil || out.Record == nil && out.Lines == nil {
		return did, err
	}
	did.Folders, err = p.cleanAside(out, &left)
	written, busy := p.lockCopies(ctx, true, copyingTakes) // against those who remove what is unfinished
	if busy != nil {
		return did, busy
	}
	defer written()
	copies, more, failed := p.copies.Clean(ctx, func(m backup.Manifest) bool {
		if p.same(m) {
			return true
		}
		// One that was carried here from a project that is not kept here is of no other.
		_, err := os.Stat(filepath.Join(filepath.Dir(p.home), filepath.Base(m.Project), "project.json"))
		return errors.Is(err, os.ErrNotExist)
	}, out)
	did.Copies = copies
	for _, l := range append(left, more...) {
		one := LeftCopy{ID: l.ID, Made: l.Made, Why: l.Why, Holds: l.Holds}
		if l.Folder != "" {
			one.Name = filepath.Base(l.Folder)
		}
		did.Left = append(did.Left, one)
	}
	return did, errors.Join(bad, err, failed)
}

// cleanJournal empties the lines of the project's own journal. It says what it could not do.
func (p *Project) cleanJournal(stays []Stay) []LeftCopy {
	which := whichLines(stays)
	if which == nil {
		return nil
	}
	holds := false
	_, err := p.journal.Empty(func(l logs.Line) bool {
		goes := which(l)
		holds = holds || goes
		return goes
	})
	if err == nil {
		return nil
	}
	return []LeftCopy{{Name: p.Name, Why: err.Error(), Holds: holds}}
}

// whichLines is nil when no line is asked for.
func whichLines(stays []Stay) func(logs.Line) bool {
	if !slices.ContainsFunc(stays, func(s Stay) bool { return s.Lines != nil }) {
		return nil
	}
	return func(l logs.Line) bool {
		return slices.ContainsFunc(stays, func(s Stay) bool { return s.Lines != nil && s.Lines(Line(l)) })
	}
}

// outNow is what has to go. The caller has the data.
func (p *Project) outNow(stays []Stay) (out backup.Out, err error) {
	if which := whichLines(stays); which != nil {
		out.Lines = func(journal []byte) []byte { return logs.Emptied(journal, which) }
		out.File = func(journal string) (bool, error) { return logs.Journal{File: journal}.Empty(which) }
	}
	out.Record, err = p.goneNow(stays)
	return out, err
}

// goneNow is nil when nothing is gone.
func (p *Project) goneNow(stays []Stay) (backup.Goes, error) {
	var all []backup.Goes
	traces := map[string][]state.Trace{} // by the kind that they remove
	telling := map[string]bool{}
	for _, s := range stays {
		if s.Removes == "" {
			continue
		}
		goes, err := p.records.Gone(s.Kind, s.Removes, s.Within)
		if err != nil {
			return nil, err
		}
		if goes != nil {
			all = append(all, goes)
		}
		traces[s.Removes] = append(traces[s.Removes], state.Trace{Kind: s.Kind, Tells: s.Tells})
		telling[s.Removes] = telling[s.Removes] || s.Tells != nil
	}
	for removes := range telling {
		if !telling[removes] {
			continue
		}
		goes, err := p.records.Outdated(removes, traces[removes])
		if err != nil {
			return nil, err
		}
		all = append(all, goes)
	}
	if len(all) == 0 {
		return nil, nil
	}
	return func(name string, read func() ([]byte, error)) (goes, stuck bool) {
		for _, one := range all {
			out, stays := one(name, read)
			if out {
				return true, false
			}
			stuck = stuck || stays
		}
		return false, stuck
	}, nil
}

func (p *Project) cleanAside(out backup.Out, left *[]backup.Left) (int, error) {
	release, err := p.access(true)
	if err != nil {
		return 0, err
	}
	defer release()
	folders, more, err := backup.CleanAside(p.home, out)
	*left = append(*left, more...)
	return folders, err
}

// Whoever writes a copy holds this file of the copies together with others who do.
// Whoever has it alone knows that none is being written.
func (p *Project) copiesLock() string { return filepath.Join(p.copies.Dir, ".lock") }

// copyingTakes is the longest that anybody waits for the copies of others.
const copyingTakes = 30 * time.Second

var errCopying = errors.New("Another copy is being saved right now.")

// writeCopies is held while a copy is written. It is had alone only for a moment, so it is
// waited for. Where the file cannot be made, no copy can be written either.
func (p *Project) writeCopies() (release func(), err error) {
	_ = os.MkdirAll(p.copies.Dir, 0o700)
	return p.lockCopies(context.Background(), true, copyingTakes)
}

// copiesWritten waits until all copies are written that were begun before, because one
// can still take in a record that is deleted now. Then it calls first, while none is being
// written, so that none that is begun later has what first takes away. Then it removes what
// others left that did not end.
func (p *Project) copiesWritten(ctx context.Context, first func()) ([]backup.Left, error) {
	if _, err := os.Stat(p.copies.Dir); err != nil {
		first()
		if _, err := os.Stat(p.copies.Dir); err != nil {
			return nil, nil
		}
	}
	release, err := p.lockCopies(ctx, false, copyingTakes)
	if err != nil {
		first()
		return nil, err
	}
	defer release()
	first()
	return p.copies.DropUnfinished(), nil
}

func (p *Project) lockCopies(ctx context.Context, shared bool, longest time.Duration) (func(), error) {
	for end := time.Now().Add(longest); ; {
		release, err := running.Lock(p.copiesLock(), shared)
		if err == nil {
			return release, nil
		}
		if !errors.Is(err, running.ErrBusy) {
			return func() {}, nil
		}
		if time.Now().After(end) {
			return nil, errCopying
		}
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-time.After(20 * time.Millisecond):
		}
	}
}

// dropUnfinishedCopies removes what was left of copies that were not saved to the end, of
// any project: the words of its records are in it. While one is being saved it is left
// for the next time.
func (p *Project) dropUnfinishedCopies() {
	if !p.copies.HasUnfinished() {
		return
	}
	release, err := running.Lock(p.copiesLock(), false)
	if err != nil {
		return
	}
	defer release()
	p.copies.DropUnfinished()
}

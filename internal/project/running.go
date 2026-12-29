package project

import (
	"errors"
	"os"
	"path/filepath"
	"time"

	"github.com/Zen1th53/marshal/internal/project/backup"
	"github.com/Zen1th53/marshal/internal/project/logs"
	"github.com/Zen1th53/marshal/internal/project/running"
	"github.com/Zen1th53/marshal/internal/project/state"
)

// Running is a Marshal that runs on this computer now, for this user.
type Running struct {
	Folder  string
	Name    string // for a title: the folder's own name
	Started time.Time
	Same    bool // it has this project open
	Self    bool // it is this program
}

// Presence says to others that this program runs. The system takes it away
// however the program ends.
type Presence struct {
	entry   *running.Entry
	project *Project
	release func()
}

func (p *Project) claim() (func(), error) {
	release, err := running.Lock(filepath.Join(p.home, "writer.lock"), false)
	if errors.Is(err, running.ErrBusy) {
		return nil, ErrOpenElsewhere
	}
	if err != nil {
		return nil, errors.New("Marshal could not lock this project.")
	}
	return release, nil
}

// Helpers can read and save records without registering a window. A restore
// needs exclusive access even against helpers already using this folder.
func (p *Project) access(write bool) (func(), error) {
	p.life.RLock()
	if write && p.closed {
		p.life.RUnlock()
		return nil, errors.New("This project is no longer open.")
	}
	release, err := running.Lock(filepath.Join(p.home, "data.lock"), true)
	if err != nil {
		p.life.RUnlock()
		return nil, errors.New("Marshal cannot access the project data right now.")
	}
	if backup.Pending(p.home) {
		release()
		p.life.RUnlock()
		return nil, errors.New("Reopen this project to recover an interrupted restore.")
	}
	return func() { release(); p.life.RUnlock() }, nil
}

func (p *Project) recoverRestore() error {
	if err := p.finishUnplanned(); err != nil {
		return err
	}
	if !backup.Pending(p.home) {
		return nil
	}
	release, err := p.claim()
	if err != nil {
		return err
	}
	defer release()
	return p.recoverLocked()
}

// finishUnplanned tidies up after a restore of an earlier version. While a Marshal has
// the project that is left alone: it did so at its start, or it is an earlier version
// that restores right now.
func (p *Project) finishUnplanned() error {
	if left, err := backup.Unplanned(p.home); err != nil || !left {
		return err
	}
	release, err := p.claim()
	if errors.Is(err, ErrOpenElsewhere) {
		return nil
	}
	if err != nil {
		return err
	}
	defer release()
	live, err := p.Running()
	if err != nil {
		return err
	}
	for _, m := range live {
		if m.Same {
			return nil
		}
	}
	return p.finishUnplannedLocked()
}

func (p *Project) finishUnplannedLocked() error {
	release, err := running.Lock(filepath.Join(p.home, "data.lock"), false)
	if err != nil {
		return errors.New("Marshal could not lock the data for recovery.")
	}
	defer release()
	return backup.FinishUnplanned(p.home, func() {
		p.warn("An earlier restore of a saved copy was cut off, so some of the data may be from that copy. What was here before was saved as a copy first.")
	})
}

func (p *Project) recoverLocked() error {
	release, err := running.Lock(filepath.Join(p.home, "data.lock"), false)
	if err != nil {
		return errors.New("Marshal could not lock the data for recovery.")
	}
	defer release()
	return p.undoRestore()
}

// undoRestore needs the data lock. A project without a journal gets none here: a copy
// brings its own along only where none is.
func (p *Project) undoRestore() error {
	pending := backup.Pending(p.home)
	if err := backup.Recover(p.home); err != nil {
		return err
	}
	if _, err := os.Stat(p.journal.File); pending && err == nil {
		p.warn("The restore of a saved copy was cut off and has been undone. The data is as it was before.")
	}
	return nil
}

// warn writes into the journal what happened to the data. "warning" is what the Logs
// page colours. A journal that cannot be written stops nothing.
func (p *Project) warn(text string) {
	_ = p.journal.Append(logs.Line{Time: time.Now().UTC(), Kind: "warning", Text: text})
}

// Enter reserves the project until Leave and lists this program as running.
// Stop startup on any error, including ErrOpenElsewhere. Call it once
// for a Marshal with windows; a helper that only reads the project does not. When the
// Marshal before was killed here, the journal says so from now on. What a killed one left
// among the system's temporary files is removed, and the records and copies it had not saved
// to the end.
func (p *Project) Enter() (*Presence, error) {
	p.life.Lock()
	defer p.life.Unlock()
	if p.owner != nil {
		return nil, ErrOpenElsewhere
	}
	p.closed = true
	release, err := p.claim()
	if err != nil {
		return nil, err
	}
	defer func() {
		if p.owner == nil {
			release()
		}
	}()
	if backup.Pending(p.home) {
		if err := p.recoverLocked(); err != nil {
			return nil, err
		}
	}
	live, err := p.Running()
	if err != nil {
		return nil, err
	}
	for _, m := range live {
		if m.Same {
			return nil, ErrOpenElsewhere
		}
	}
	if left, err := backup.Unplanned(p.home); err != nil {
		return nil, err
	} else if left {
		if err := p.finishUnplannedLocked(); err != nil {
			return nil, err
		}
	}
	backup.ClearStages(p.home)
	p.dropUnfinished()
	p.dropUnfinishedCopies()
	state.ClearEarlier()
	e, err := running.Enter(p.running, running.Marshal{Project: p.ID, Folder: p.Folder, Started: time.Now().UTC()})
	if err != nil {
		return nil, err
	}
	p.self.Store(&e.File)
	p.owner = &Presence{entry: e, project: p, release: release}
	p.closed = false
	return p.owner, nil
}

// dropUnfinished removes what saves that were cut off left of their records, also of those
// that were deleted since. Every save holds the data lock, so none runs while this has it
// alone. When somebody uses the data just now, it is left for the next start.
func (p *Project) dropUnfinished() {
	if !p.records.HasUnfinished() {
		return
	}
	release, err := running.Lock(filepath.Join(p.home, "data.lock"), false)
	if err != nil {
		return
	}
	defer release()
	p.records.DropAllUnfinished()
}

// Leave takes this program off the list. Call it once, at the end.
func (pr *Presence) Leave() {
	p := pr.project
	p.life.Lock()
	defer p.life.Unlock()
	if p.owner != pr {
		return
	}
	p.self.Store(nil)
	p.owner = nil
	p.closed = true
	pr.entry.Leave()
	pr.release()
}

// Running returns the Marshals that run on this computer, the first started
// first, with this program when it has entered. Those in the same folder come
// with Same.
func (p *Project) Running() ([]Running, error) {
	found, err := running.List(p.running, p.cutOff)
	if err != nil {
		return nil, err
	}
	self := p.self.Load()
	var all []Running
	for _, m := range found {
		all = append(all, Running{
			Folder: m.Folder, Name: filepath.Base(m.Folder), Started: m.Started,
			Same: m.Project == p.ID, Self: self != nil && *self == m.File,
		})
	}
	return all, nil
}

// cutOff writes into the journal of its project that a Marshal ended without closing.
// Whichever Marshal finds that out writes it, also one in another folder, so the time
// of the line is not that of the end.
func (p *Project) cutOff(m running.Marshal) {
	home := filepath.Join(filepath.Dir(p.home), filepath.Base(m.Project))
	if _, err := os.Stat(filepath.Join(home, "project.json")); err != nil {
		return // nothing is kept for it any more
	}
	release, err := running.Lock(filepath.Join(home, "data.lock"), true)
	if err != nil {
		return
	}
	defer release()
	if backup.Pending(home) {
		return
	}
	// "warning" is what the Logs page colours and counts as one. A journal that cannot
	// be written stops nothing.
	_ = logs.Journal{File: filepath.Join(home, "journal.jsonl")}.Append(logs.Line{Time: time.Now().UTC(), Kind: "warning",
		Text: "An earlier Marshal ended without closing in order. What was still running in it was cut off."})
}

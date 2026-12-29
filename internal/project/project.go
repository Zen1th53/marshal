package project

import (
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"sync"
	"sync/atomic"
	"time"

	"github.com/Zen1th53/marshal/internal/project/backup"
	"github.com/Zen1th53/marshal/internal/project/logs"
	opennode "github.com/Zen1th53/marshal/internal/project/open"
	"github.com/Zen1th53/marshal/internal/project/places"
	"github.com/Zen1th53/marshal/internal/project/state"
)

// Project is the handle of one opened folder. It may be used from several
// goroutines. Only one Marshal may Enter a project at a time.
type Project struct {
	ID     string // stays the same for this folder
	Folder string // absolute, symbolic links resolved
	Name   string // for a title: the folder's own name

	records  state.Store
	sessions state.Store // which sessions of the engines are Marshal's own
	figures  state.Store // what was measured here
	figuring sync.Mutex  // one new figure at a time
	journal  logs.Journal
	copies   *backup.Shelf
	home     string                 // the project's own state place
	running  string                 // where the running Marshals of this user are listed
	self     atomic.Pointer[string] // this program's own entry there

	cleaning sync.Mutex // one cleaning of the copies at a time

	life    sync.RWMutex
	owner   *Presence
	closed  bool
	earlier earlierState
}

// Record is one saved thing. Whoever saves it chooses the kind, a plain word
// such as "turn", and the key; the bytes are kept as they are.
type Record struct {
	Kind  string
	Key   string
	Bytes []byte
	Time  time.Time // left empty: the time of the Put
}

// Line is one line of the journal.
type Line struct {
	Time time.Time // left empty: now
	Text string    // a short plain sentence
	Kind string    // may stay empty

	// Here is the same with names: the task, the worker, what a review found. It
	// is for this computer's windows, which show it instead of Text when it is
	// there. It never goes into a report; Text does, and so names nothing.
	Here string
}

// Recent is a folder that was opened before.
type Recent struct {
	Folder string
	Name   string
	Opened time.Time // the last time
}

// KeepIn sets the folder where everything is kept, instead of the user's own
// state folder. Call it before the first Open.
func (h *Head) KeepIn(dir string) { h.dir = dir }

// Place is the folder where everything of this user is kept: the one given to
// KeepIn, or else the user's own state folder. It writes nothing, so the folder
// may not be there yet.
func (h *Head) Place() (string, error) { return h.kept() }

// Open opens any folder. It scans nothing and writes nothing into the folder.
// Another project may be open meanwhile; none has to be closed. That a folder is
// gone, is a file or is not allowed is one sentence for the user.
func (h *Head) Open(folder string) (*Project, error) {
	dir, err := h.projects()
	if err != nil {
		return nil, err
	}
	p, err := opennode.Open(dir, folder)
	if err != nil {
		return nil, err
	}
	home := filepath.Join(dir, p.ID)
	opened := &Project{
		ID: p.ID, Folder: p.Folder, Name: filepath.Base(p.Folder),
		records:  state.Store{Dir: filepath.Join(home, "records")},
		sessions: state.Store{Dir: filepath.Join(home, "sessions")},
		figures:  state.Store{Dir: filepath.Join(home, "figures")},
		journal:  logs.Journal{File: filepath.Join(home, "journal.jsonl")},
		copies:   &backup.Shelf{Dir: filepath.Join(filepath.Dir(dir), "copies")},
		home:     home,
		running:  filepath.Join(filepath.Dir(dir), "running"),
	}
	if err := opened.recoverRestore(); err != nil {
		return nil, err
	}
	return opened, nil
}

// Recent returns the folders opened before, newest first. A folder may be gone
// by now; Open says so.
func (h *Head) Recent() ([]Recent, error) {
	dir, err := h.projects()
	if err != nil {
		return nil, err
	}
	known, err := opennode.Recent(dir)
	if err != nil {
		return nil, err
	}
	var list []Recent
	for _, p := range known {
		list = append(list, Recent{Folder: p.Folder, Name: filepath.Base(p.Folder), Opened: p.Opened})
	}
	return list, nil
}

// Place returns the folder of that name inside this project's state place, for
// files another part of Marshal keeps for this project, and makes it when it is
// not there. The name is a plain word: letters, digits and dashes; capital and
// small letters name the same folder. The project never looks into the folder
// and never removes it.
func (p *Project) Place(name string) (string, error) {
	release, err := p.access(true)
	if err != nil {
		return "", err
	}
	defer release()
	return places.Make(p.home, name)
}

// Put saves a record in one step, in place of the one with the same kind and
// key. After a crash the old or the new one is there, never a half.
func (p *Project) Put(r Record) error {
	release, err := p.access(true)
	if err != nil {
		return err
	}
	defer release()
	return put(p.records, r)
}

// Get returns a record, and false when there is none.
func (p *Project) Get(kind, key string) (Record, bool, error) {
	release, err := p.access(false)
	if err != nil {
		return Record{}, false, err
	}
	defer release()
	return get(p.records, kind, key)
}

// List returns the records of a kind, oldest first by their time, then by key.
// When some cannot be read, the others are returned together with the error.
func (p *Project) List(kind string) ([]Record, error) {
	release, err := p.access(false)
	if err != nil {
		return nil, err
	}
	defer release()
	return list(p.records, kind)
}

func put(s state.Store, r Record) error {
	if r.Time.IsZero() {
		r.Time = time.Now()
	}
	r.Time = r.Time.UTC()
	return s.Put(state.Record(r))
}

func get(s state.Store, kind, key string) (Record, bool, error) {
	r, found, err := s.Get(kind, key)
	return Record(r), found, err
}

func list(s state.Store, kind string) ([]Record, error) {
	found, err := s.List(kind)
	var all []Record
	for _, r := range found {
		all = append(all, Record(r))
	}
	return all, err
}

// Delete removes a record. Removing one that is not there is no error.
func (p *Project) Delete(kind, key string) error {
	release, err := p.access(true)
	if err != nil {
		return err
	}
	defer release()
	return p.records.Delete(kind, key)
}

// Log appends one line to the journal.
func (p *Project) Log(l Line) error {
	if l.Time.IsZero() {
		l.Time = time.Now()
	}
	l.Time = l.Time.UTC()
	release, err := p.access(true)
	if err != nil {
		return err
	}
	defer release()
	return p.journal.Append(logs.Line(l))
}

// LastLines returns the last n lines of the journal, the newest at the end.
func (p *Project) LastLines(n int) ([]Line, error) {
	release, err := p.access(false)
	if err != nil {
		return nil, err
	}
	defer release()
	found, err := p.journal.Last(n)
	var list []Line
	for _, l := range found {
		list = append(list, Line(l))
	}
	return list, err
}

// projects is the folder that holds one sub-folder per project.
func (h *Head) projects() (string, error) {
	dir, err := h.kept()
	if err != nil {
		return "", err
	}
	return filepath.Join(dir, "projects"), nil
}

// kept is the folder where everything is kept.
func (h *Head) kept() (string, error) {
	if h.dir != "" {
		return h.dir, nil
	}
	return stateDir()
}

// stateDir is a folder of its own beside what earlier versions keep for this
// user, so that they do not meet:
//
//	macOS   ~/Library/Application Support/Marshal/tree
//	others  $XDG_STATE_HOME/marshal/tree or ~/.local/state/marshal/tree
func stateDir() (string, error) {
	home, err := os.UserHomeDir()
	if err != nil || !filepath.IsAbs(home) {
		return "", errors.New("this user has no home folder, so Marshal has no place to save")
	}
	if runtime.GOOS == "darwin" {
		return filepath.Join(home, "Library", "Application Support", "Marshal", "tree"), nil
	}
	if dir := os.Getenv("XDG_STATE_HOME"); filepath.IsAbs(dir) {
		return filepath.Join(dir, "marshal", "tree"), nil
	}
	return filepath.Join(home, ".local", "state", "marshal", "tree"), nil
}

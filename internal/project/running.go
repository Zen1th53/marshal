package project

import (
	"path/filepath"
	"time"

	"github.com/Zen1th53/marshal/internal/project/running"
)

// Running is a Marshal that runs on this computer now, for this user.
type Running struct {
	Folder  string
	Name    string // for a title: the folder's own name
	Started time.Time
	Web     string // the address of its Web window; "" when it told none
	Same    bool   // it has this project open
	Self    bool   // it is this program

	Background bool   // it needs no terminal, and a terminal can join it; see Background
	Version    string // of one in the background; "" when it is not known
}

// Presence says to others that this program runs. The system takes it away
// however the program ends.
type Presence struct{ entry *running.Entry }

// Enter lists this program as a Marshal that has the project open. Call it once
// for a Marshal with windows; a helper that only reads the project does not.
func (p *Project) Enter() (*Presence, error) {
	e, err := running.Enter(p.running, running.Marshal{Project: p.ID, Folder: p.Folder, Started: time.Now().UTC()})
	if err != nil {
		return nil, err
	}
	p.self.Store(&e.File)
	return &Presence{e}, nil
}

// TellWeb tells the address of this program's Web window, so that another start
// can open it. Only this user can read it. "" takes it back.
func (p *Presence) TellWeb(address string) error { return p.entry.TellWeb(address) }

// Move says that this program has another project open now, or the same one
// opened anew. Its time and its Web address stay, and it is on the list all the
// while. to must come from the same head. After an error the list still names the
// project before.
func (p *Presence) Move(to *Project) error {
	before := to.self.Swap(&p.entry.File) // first, so that to never takes this program for another one
	if err := p.entry.Move(to.ID, to.Folder); err != nil {
		to.self.Store(before)
		return err
	}
	return nil
}

// Leave takes this program off the list. Call it once, at the end.
func (p *Presence) Leave() { p.entry.Leave() }

// Running returns the Marshals that run on this computer, the first started
// first, with this program when it has entered. Those in the same folder come
// with Same.
func (p *Project) Running() ([]Running, error) {
	found, err := running.List(p.running)
	if err != nil {
		return nil, err
	}
	self := p.self.Load()
	var all []Running
	for _, m := range found {
		all = append(all, Running{
			Folder: m.Folder, Name: filepath.Base(m.Folder), Started: m.Started, Web: m.Web,
			Same: m.Project == p.ID, Self: self != nil && *self == m.File,
			Background: m.Door != "", Version: m.Version,
		})
	}
	return all, nil
}

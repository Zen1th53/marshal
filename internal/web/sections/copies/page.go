package copies

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"slices"
	"sync"
	"time"
)

// Needs is what the saved copies need from outside. Each may be nil: then that part
// is not offered. Without List there are none on the page.
type Needs struct {
	// List are the copies, the newest first, and how many cannot be read.
	List func() (all []Copy, unreadable int, err error)
	Save func() error
	// Check reads a copy through and says what is wrong with it.
	Check func(id string) error
	// Restore puts a copy in the place of what is there now, which is saved as a copy
	// first. The page does not ask for it while a reply or a job runs. What is open
	// has to be read anew afterwards: then says in one sentence what the user has to
	// do for that; empty when it was done.
	Restore func(id string) (then string, err error)
	Remove  func(id string) error
	// Open gives a copy as one file for a download, and Take adds such a file to the
	// list. The caller closes what Open gives. Take must read to EOF before
	// publishing the copy and discard partial data on any read error.
	Open func(id string) (name string, content io.ReadCloser, err error)
	Take func(from io.Reader) error
}

// Copy is one saved copy.
type Copy struct {
	ID     string    `json:"id"`
	Made   time.Time `json:"made"`
	Name   string    `json:"name"`   // of the project's folder then
	Same   bool      `json:"same"`   // it is of this project
	Safety bool      `json:"safety"` // made by itself before another one was brought back
	Size   int64     `json:"size"`   // bytes
}

type fields = map[string]any

// File is a copy on its way to the browser.
type File struct {
	Name string
	io.ReadCloser
}

// Page keeps the list as it was read last.
type Page struct {
	needs   Needs
	busy    func() bool
	ctx     context.Context
	changed func()
	running sync.WaitGroup
	one     sync.Mutex // one change at a time
	reading sync.Mutex // one reading at a time, so that the last one counts

	mu         sync.Mutex
	all        []Copy
	unreadable int
	trouble    string
	then       string
	loaded     bool
}

// every is how often the page looks for a copy that another window has saved or removed.
const every = 3 * time.Second

// New makes the page. busy tells whether something runs that would lose its ground
// when a copy is brought back.
func New(needs Needs, busy func() bool) *Page {
	return &Page{needs: needs, busy: busy, changed: func() {}}
}

// Begin reads the list beside the page.
func (p *Page) Begin(ctx context.Context, changed func()) {
	p.ctx, p.changed = ctx, changed
	if p.needs.List == nil {
		return
	}
	p.running.Add(1)
	go func() {
		defer p.running.Done()
		p.load()
		tick := time.NewTicker(every)
		defer tick.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-tick.C:
			}
			p.load()
		}
	}()
}

// Wait returns when nothing of the page runs any more.
func (p *Page) Wait() { p.running.Wait() }

// load reads the list, and tells when it is another one than before.
func (p *Page) load() {
	p.reading.Lock()
	defer p.reading.Unlock()
	all, unreadable, err := p.needs.List()
	trouble := ""
	if err != nil {
		trouble = err.Error()
	}
	p.mu.Lock()
	same := p.loaded && p.unreadable == unreadable && p.trouble == trouble &&
		slices.EqualFunc(p.all, all, func(a, b Copy) bool {
			when := a.Made.Equal(b.Made)
			a.Made = b.Made
			return when && a == b
		})
	p.all, p.unreadable, p.trouble, p.loaded = all, unreadable, trouble, true
	p.mu.Unlock()
	if !same {
		p.changed()
	}
}

// Frame is what the page draws.
func (p *Page) Frame() any {
	p.mu.Lock()
	defer p.mu.Unlock()
	n := p.needs
	return fields{"ready": n.List != nil, "loaded": p.loaded, "copies": append([]Copy{}, p.all...), "unreadable": p.unreadable, "trouble": p.trouble, "then": p.then,
		"can": fields{"save": n.Save != nil, "check": n.Check != nil, "restore": n.Restore != nil, "remove": n.Remove != nil, "open": n.Open != nil, "take": n.Take != nil}}
}

func (p *Page) known(id string) bool {
	p.mu.Lock()
	defer p.mu.Unlock()
	return slices.ContainsFunc(p.all, func(c Copy) bool { return c.ID == id })
}

// Read gives one copy as a File.
func (p *Page) Read(ask func(string) string) any {
	id := ask("id")
	if ask("what") != "file" || p.needs.Open == nil || !p.known(id) {
		return outcome(errors.New("This copy is not here any more."))
	}
	name, content, err := p.needs.Open(id)
	if err != nil {
		return outcome(err)
	}
	return File{name, content}
}

// Take adds a file that Read gave, here or on another computer.
func (p *Page) Take(from io.Reader) any {
	if p.needs.Take == nil {
		return outcome(errors.New("This is not offered here."))
	}
	return p.change(func() error { return p.needs.Take(from) })
}

// change does one thing and reads the list again.
func (p *Page) change(f func() error) any {
	if !p.one.TryLock() {
		return outcome(errors.New("Something is being done with the copies already. Wait a moment."))
	}
	defer p.one.Unlock()
	err := f()
	if p.needs.List != nil {
		p.load()
		p.changed()
	}
	return outcome(err)
}

// Do carries out one press.
func (p *Page) Do(action string, body json.RawMessage) any {
	var q struct {
		ID string `json:"id"`
	}
	if json.Unmarshal(body, &q) != nil {
		return outcome(errors.New("The request could not be read."))
	}
	n := p.needs
	if action == "save" && n.Save != nil {
		return p.change(n.Save)
	}
	if !p.known(q.ID) {
		return outcome(errors.New("This copy is not here any more."))
	}
	switch {
	case action == "check" && n.Check != nil:
		return outcome(n.Check(q.ID))
	case action == "remove" && n.Remove != nil:
		return p.change(func() error { return n.Remove(q.ID) })
	case action == "restore" && n.Restore != nil:
		if p.busy() {
			return outcome(errors.New("A reply or a worker still runs. Wait for its end or stop it, then press again."))
		}
		return p.change(func() error {
			then, err := n.Restore(q.ID)
			if err == nil {
				p.mu.Lock()
				p.then = then
				p.mu.Unlock()
			}
			return err
		})
	}
	return outcome(errors.New("This is not offered here."))
}

func outcome(err error) any {
	if err != nil {
		return fields{"status": "refused", "text": err.Error()}
	}
	return fields{"status": "done"}
}

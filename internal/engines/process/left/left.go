package left

import (
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
)

const ending = ".running.json"

// Mark is one process: its number, and when it started as the kernel tells it, so that
// the number of a later program is never taken for it.
type Mark struct {
	PID   int    `json:"pid"`
	Start string `json:"start"`
}

type record struct {
	Boot    string `json:"boot"`
	Owner   Mark   `json:"owner"`
	Members []Mark `json:"members"`
}

// Book is the folder with one file for each program that runs with what it started.
// Several Marshals can share it. Boot tells the starts of the computer apart where Mark
// does not; Owner is the Marshal that writes.
type Book struct {
	Folder, Boot string
	Owner        Mark
}

// Page is the file of one program.
type Page struct {
	book Book
	path string

	mu   sync.Mutex
	last []Mark
	over bool
}

// Open writes down a program that has just started. A page that cannot be written is
// nil, which its methods allow: the program runs all the same.
func (b Book) Open(first Mark) *Page {
	if first.PID <= 1 || first.Start == "" || b.Owner.Start == "" || os.MkdirAll(b.Folder, 0o700) != nil {
		return nil
	}
	file, err := os.CreateTemp(b.Folder, "*"+ending)
	if err != nil {
		return nil
	}
	_ = file.Close()
	p := &Page{book: b, path: file.Name()}
	p.Now([]Mark{first})
	return p
}

// Now writes what runs at this moment, if that has changed.
func (p *Page) Now(members []Mark) {
	if p == nil {
		return
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	members = slices.Clone(members)
	slices.SortFunc(members, func(a, b Mark) int { return a.PID - b.PID })
	if p.over || len(members) == 0 || slices.Equal(members, p.last) {
		return
	}
	data, err := json.Marshal(record{p.book.Boot, p.book.Owner, members})
	if err != nil {
		return
	}
	// Whole or not at all, since a crash can come at any moment.
	next := p.path + ".new"
	if os.WriteFile(next, data, 0o600) == nil && os.Rename(next, p.path) == nil {
		p.last = members
	}
}

// Close forgets the program, when nothing of it runs any more.
func (p *Page) Close() {
	if p == nil {
		return
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	p.over = true
	_ = os.Remove(p.path)
}

// Left are the programs whose Marshal is gone, each with its marks. runs reports whether
// exactly this process still runs; with an error nobody knows, and the page is left for
// another time. forget removes the page once nothing of it runs.
func (b Book) Left(runs func(Mark) (bool, error), each func(members []Mark, forget func())) {
	entries, _ := os.ReadDir(b.Folder)
	for _, e := range entries {
		if !strings.HasSuffix(e.Name(), ending) {
			continue
		}
		path := filepath.Join(b.Folder, e.Name())
		forget := func() { _ = os.Remove(path) }
		data, err := os.ReadFile(path)
		var r record
		if err != nil || json.Unmarshal(data, &r) != nil || r.Owner.PID <= 1 || r.Owner.Start == "" {
			continue // another Marshal is just writing it
		}
		if r.Boot != b.Boot {
			forget() // nothing outlives the computer's own end
			continue
		}
		if lives, err := runs(r.Owner); err != nil || lives {
			continue
		}
		each(slices.DeleteFunc(r.Members, func(m Mark) bool { return m.PID <= 1 || m.Start == "" }), forget)
	}
}

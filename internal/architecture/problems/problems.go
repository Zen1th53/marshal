package problems

import (
	"encoding/json"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"sync"
	"time"
)

// Finding is what a comparison says about one place.
type Finding struct {
	Key     string `json:"key"` // the same for the same thing in another comparison
	Part    string `json:"part,omitempty"`
	Line    string `json:"line,omitempty"`
	File    string `json:"file,omitempty"`
	At      int    `json:"at,omitempty"`
	Text    string `json:"text"`
	Unknown bool   `json:"unknown,omitempty"`
}

// Report is one comparison.
type Report struct {
	Revision int       `json:"revision"`
	Digest   string    `json:"digest"` // of the map
	State    string    `json:"state"`  // of the project's files
	Made     time.Time `json:"made"`
	Findings []Finding `json:"findings"`
}

// Followed is a difference from the first comparison that had it on.
type Followed struct {
	Finding
	Since   time.Time `json:"since"`
	Gone    time.Time `json:"gone,omitzero"` // when a comparison no longer had it
	Planned bool      `json:"planned,omitempty"`
}

type kept struct {
	Last     *Report    `json:"last"`
	Followed []Followed `json:"followed"`
}

// mostGone is how many differences that are gone are remembered.
const mostGone = 200

// Book keeps them in one file. All of it can be found again by comparing, so a
// damaged file counts as none.
type Book struct {
	file string

	mu   sync.Mutex
	held kept
	seen fs.FileInfo // the file that held was read from
}

// In returns the book in a folder. It does not touch the disk.
func In(folder string) *Book { return &Book{file: filepath.Join(folder, "compared.json")} }

func (b *Book) read() (kept, error) {
	info, err := os.Stat(b.file)
	if errors.Is(err, fs.ErrNotExist) {
		return kept{}, nil
	}
	if err != nil {
		return kept{}, err
	}
	if b.seen != nil && os.SameFile(b.seen, info) && b.seen.ModTime().Equal(info.ModTime()) && b.seen.Size() == info.Size() {
		return b.held, nil
	}
	data, err := os.ReadFile(b.file)
	if err != nil {
		return kept{}, err
	}
	var k kept
	if json.Unmarshal(data, &k) != nil {
		k = kept{}
	}
	b.held, b.seen = k, info
	return k, nil
}

func (b *Book) write(k kept) error {
	data, err := json.Marshal(k)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(b.file), 0o700); err != nil {
		return err
	}
	f, err := os.CreateTemp(filepath.Dir(b.file), "new-*")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	_, err = f.Write(data)
	if closeErr := f.Close(); err == nil {
		err = closeErr
	}
	if err != nil {
		return err
	}
	b.seen = nil
	return os.Rename(f.Name(), b.file)
}

// Last returns the last comparison, or nil.
func (b *Book) Last() (*Report, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	k, err := b.read()
	return k.Last, err
}

// Keep takes in a comparison of the files as they are now.
func (b *Book) Keep(r Report) error {
	b.mu.Lock()
	defer b.mu.Unlock()
	k, err := b.read()
	if err != nil {
		return err
	}
	now, unclear := map[string]Finding{}, map[string]bool{}
	for _, f := range r.Findings {
		if f.Unknown {
			unclear[f.File] = true
		} else {
			now[f.Key] = f
		}
	}
	var open, gone []Followed
	for _, f := range k.Followed {
		found, still := now[f.Key]
		delete(now, f.Key)
		switch {
		case still && !f.Gone.IsZero(): // it is back
			open = append(open, Followed{Finding: found, Since: r.Made})
		case still:
			f.Finding = found
			open = append(open, f)
		case !f.Gone.IsZero():
			gone = append(gone, f)
		case f.File != "" && unclear[f.File]: // it may still be there
			open = append(open, f)
		default:
			f.Gone = r.Made
			gone = append(gone, f)
		}
	}
	for _, f := range r.Findings { // in their order
		if _, ok := now[f.Key]; ok && !f.Unknown {
			delete(now, f.Key)
			open = append(open, Followed{Finding: f, Since: r.Made})
		}
	}
	slices.SortStableFunc(gone, func(a, b Followed) int { return b.Gone.Compare(a.Gone) })
	return b.write(kept{Last: &r, Followed: append(open, gone[:min(mostGone, len(gone))]...)})
}

// All returns the differences that are there, then those that are gone.
func (b *Book) All() ([]Followed, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	k, err := b.read()
	return slices.Clone(k.Followed), err
}

// Plan marks a difference as one that will be mended, or takes the mark away.
func (b *Book) Plan(key string, planned bool) error {
	b.mu.Lock()
	defer b.mu.Unlock()
	k, err := b.read()
	if err != nil {
		return err
	}
	k.Followed = slices.Clone(k.Followed)
	for i, f := range k.Followed {
		if f.Key == key && f.Gone.IsZero() {
			k.Followed[i].Planned = planned
			return b.write(k)
		}
	}
	return errors.New("this difference is not there any more")
}

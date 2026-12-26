package running

import (
	"bytes"
	"cmp"
	"encoding/json"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"
)

// Marshal is one that runs.
type Marshal struct {
	Project string    `json:"project"`
	Folder  string    `json:"folder"`
	Started time.Time `json:"started"`

	File string `json:"-"` // tells one from another
}

var ErrBusy = errors.New("The project is in use.")

const suffix = ".run"

// Entry is the file of a running Marshal. It is locked as long as the program
// runs. The system lets go of the lock however the program ends, so the lock
// tells who is there, and nobody has to ask about process numbers.
type Entry struct {
	File string
	f    *os.File
}

// Enter writes down that this program runs. dir holds a file for each.
func Enter(dir string, m Marshal) (*Entry, error) {
	e, err := enter(dir, m)
	if err != nil {
		return nil, errors.New("Marshal could not register this launch.")
	}
	return e, nil
}

func enter(dir string, m Marshal) (*Entry, error) {
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return nil, err
	}
	f, err := os.CreateTemp(dir, ".new-*") // mode 0600
	if err != nil {
		return nil, err
	}
	e := &Entry{f: f, File: filepath.Join(dir, strings.TrimPrefix(filepath.Base(f.Name()), ".new-")+suffix)}
	// It gets its name only when it is locked and whole: one with a name and no
	// lock was left behind.
	if err = hold(f); err == nil {
		err = json.NewEncoder(f).Encode(m)
	}
	if err == nil {
		err = os.Rename(f.Name(), e.File)
	}
	if err != nil {
		os.Remove(f.Name())
		f.Close()
		return nil, err
	}
	return e, nil
}

// Leave takes the entry away.
func (e *Entry) Leave() {
	os.Remove(e.File)
	e.f.Close()
}

// List returns those that run now, the first started first, and removes what
// others left behind. leftBy is called once for each program that
// could not take its own away, because it was killed or the computer went off.
func List(dir string, leftBy func(Marshal)) ([]Marshal, error) {
	entries, err := os.ReadDir(dir)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, errors.New("Marshal could not list the running programs.")
	}
	var all []Marshal
	for _, entry := range entries {
		file := filepath.Join(dir, entry.Name())
		if !strings.HasSuffix(file, suffix) {
			continue
		}
		f, err := os.Open(file)
		if err != nil {
			continue // it has just left
		}
		if !held(f) {
			data, _ := os.ReadFile(file)
			f.Close()
			// Of several programs that look at once, one removes it. One that left in
			// order has removed it before it let go of the lock.
			if m, ok := last(data); os.Remove(file) == nil && ok {
				leftBy(m)
			}
			continue
		}
		data, err := os.ReadFile(file)
		f.Close()
		if m, ok := last(data); err == nil && ok {
			m.File = file
			all = append(all, m)
		}
	}
	slices.SortFunc(all, func(a, b Marshal) int {
		return cmp.Or(a.Started.Compare(b.Started), cmp.Compare(a.File, b.File))
	})
	return all, nil
}

// Older entries can contain several lines. Ignore an incomplete final line.
func last(data []byte) (m Marshal, ok bool) {
	for line := range bytes.Lines(data) {
		var one Marshal
		if bytes.HasSuffix(line, []byte("\n")) && json.Unmarshal(line, &one) == nil {
			m, ok = one, true
		}
	}
	return m, ok
}

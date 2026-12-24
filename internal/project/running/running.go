package running

import (
	"bytes"
	"cmp"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"
)

// Marshal is one that runs.
type Marshal struct {
	Project string    `json:"project"`
	Folder  string    `json:"folder"`
	Started time.Time `json:"started"`
	Web     string    `json:"web,omitempty"` // the address of its Web window, when it told one

	// Door is where a terminal comes in, when it runs in the background.
	Door    string `json:"door,omitempty"`
	Version string `json:"version,omitempty"` // told with the door

	File string `json:"-"` // tells one from another
}

const suffix = ".run"

// Entry is the file of a running Marshal. It is locked as long as the program
// runs. The system lets go of the lock however the program ends, so the lock
// tells who is there, and nobody has to ask about process numbers.
type Entry struct {
	File string
	f    *os.File

	mu   sync.Mutex
	says Marshal
}

// Enter writes down that this program runs. dir holds a file for each.
func Enter(dir string, m Marshal) (*Entry, error) {
	e, err := enter(dir, m)
	if err != nil {
		return nil, fmt.Errorf("this Marshal cannot be listed as running: %w", err)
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
		err = e.write(m)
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

// TellWeb writes down the address of the Web window. "" takes it back.
func (e *Entry) TellWeb(address string) error {
	e.mu.Lock()
	defer e.mu.Unlock()
	m := e.says
	m.Web = address
	if err := e.write(m); err != nil {
		return fmt.Errorf("the address of the Web window cannot be written down: %w", err)
	}
	return nil
}

// TellDoor writes down where a terminal comes in. An empty door takes it back.
func (e *Entry) TellDoor(door, version string) error {
	e.mu.Lock()
	defer e.mu.Unlock()
	m := e.says
	m.Door, m.Version = door, version
	if err := e.write(m); err != nil {
		return fmt.Errorf("that this Marshal runs in the background cannot be written down: %w", err)
	}
	return nil
}

// Move writes down that the program has another project open now. The rest stays.
func (e *Entry) Move(project, folder string) error {
	e.mu.Lock()
	defer e.mu.Unlock()
	m := e.says
	m.Project, m.Folder = project, folder
	if err := e.write(m); err != nil {
		return fmt.Errorf("the change of the project cannot be written down: %w", err)
	}
	return nil
}

// write adds a line; the last whole one counts. When it fails, what was said
// before still counts.
func (e *Entry) write(m Marshal) error {
	data, err := json.Marshal(m)
	if err != nil {
		return err
	}
	if _, err = e.f.Write(append(data, '\n')); err == nil {
		e.says = m
	}
	return err
}

// Leave takes the entry away.
func (e *Entry) Leave() {
	os.Remove(e.File)
	e.f.Close()
}

// List returns those that run now, the first started first, and removes what
// others left behind. leftBy, which may be nil, is called once for each program that
// could not take its own away, because it was killed or the computer went off.
func List(dir string, leftBy func(Marshal)) ([]Marshal, error) {
	entries, err := os.ReadDir(dir)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("the running Marshals cannot be listed: %w", err)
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
			data, err := os.ReadFile(file)
			f.Close()
			if err == nil {
				removeDoor(data)
			}
			// Of several programs that look at once, one removes it. One that left in
			// order has removed it before it let go of the lock.
			if m, ok := last(data); os.Remove(file) == nil && ok && leftBy != nil {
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

// removeDoor removes the socket that a program left behind which could not end in
// order, and the folder that was made only for it.
func removeDoor(data []byte) {
	if m, ok := last(data); ok && strings.HasSuffix(m.Door, ".door") {
		os.Remove(m.Door)
		if folder := filepath.Dir(m.Door); strings.HasPrefix(filepath.Base(folder), "marshal-door-") {
			os.Remove(folder)
		}
	}
}

func last(data []byte) (m Marshal, ok bool) {
	for line := range bytes.Lines(data) {
		var one Marshal
		if bytes.HasSuffix(line, []byte("\n")) && json.Unmarshal(line, &one) == nil {
			m, ok = one, true
		}
	}
	return m, ok
}

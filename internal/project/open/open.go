package opennode

import (
	"cmp"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"time"
)

// Project is one folder Marshal was opened in.
type Project struct {
	ID     string    `json:"id"`
	Folder string    `json:"folder"` // absolute, symbolic links resolved
	Opened time.Time `json:"opened"` // the last time
	Marker marker    `json:"marker"`
}

const recordName = "project.json"

// Open returns the project of a folder and remembers that it was opened. dir
// is where the projects are kept, one sub-folder each, named by the id.
// Nothing is written into the user's folder.
func Open(dir, folder string) (Project, error) {
	folder, err := resolve(folder)
	if err != nil {
		return Project{}, err
	}
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return Project{}, fmt.Errorf("Marshal's own folder cannot be made: %w", err)
	}
	// Finding and remembering are one step, so that two programs opening a new
	// folder at once get one id.
	unlock, err := lock(filepath.Join(dir, "open.lock"))
	if err != nil {
		return Project{}, fmt.Errorf("the list of projects cannot be locked: %w", err)
	}
	defer unlock()

	known, err := readAll(dir)
	if err != nil {
		return Project{}, err
	}
	seen := readMarker(folder)
	p, found := find(known, folder, seen)
	if !found {
		p = Project{ID: newID()}
	}
	p.Folder = folder
	p.Opened = time.Now().UTC()
	if seen != (marker{}) {
		p.Marker = seen
	}
	if err := save(dir, p); err != nil {
		return Project{}, fmt.Errorf("the project cannot be remembered: %w", err)
	}
	return p, nil
}

// Recent returns the projects opened before, newest first, each folder once.
func Recent(dir string) ([]Project, error) {
	known, err := readAll(dir)
	if err != nil {
		return nil, err
	}
	listed := map[string]bool{}
	return slices.DeleteFunc(known, func(p Project) bool {
		again := listed[p.Folder]
		listed[p.Folder] = true
		return again
	}), nil
}

// find decides which known project, newest first, a folder holds.
func find(known []Project, folder string, seen marker) (Project, bool) {
	// The same place, and no marker that says another project is there now.
	for _, p := range known {
		if sameFolder(p.Folder, folder) && (seen == (marker{}) || p.Marker.Project == seen.Project) {
			return p, true
		}
	}
	if seen != (marker{}) {
		// The marker of another place: the project moved here if that place does
		// not hold it any more. If it does, this is a copy, a project of its own.
		// When two places lost it, nobody can say which of them moved here.
		var moved []Project
		for _, p := range known {
			if p.Marker == seen && !sameFolder(p.Folder, folder) && readMarker(p.Folder) != seen {
				moved = append(moved, p)
			}
		}
		if len(moved) == 1 {
			return moved[0], true
		}
	}
	// The same place, which has got its marker since the last time.
	for _, p := range known {
		if sameFolder(p.Folder, folder) && p.Marker == (marker{}) {
			return p, true
		}
	}
	return Project{}, false
}

func resolve(folder string) (string, error) {
	if folder == "" {
		return "", errors.New("No folder was chosen.")
	}
	asked, err := filepath.Abs(folder)
	if err != nil {
		return "", unusable(folder, err)
	}
	if folder, err = filepath.EvalSymlinks(asked); err != nil {
		return "", unusable(asked, err)
	}
	info, err := os.Stat(folder)
	if err != nil {
		return "", unusable(asked, err)
	}
	if !info.IsDir() {
		return "", fmt.Errorf("%s is a file, not a folder.", asked)
	}
	return folder, nil
}

// unusable says in one sentence for the user why a folder cannot be opened.
func unusable(folder string, err error) error {
	switch {
	case errors.Is(err, fs.ErrNotExist):
		return fmt.Errorf("There is no folder %s.", folder)
	case errors.Is(err, fs.ErrPermission):
		return fmt.Errorf("Marshal is not allowed to open the folder %s.", folder)
	}
	return fmt.Errorf("The folder %s cannot be opened.", folder)
}

func newID() string {
	b := make([]byte, 16)
	rand.Read(b) // never fails
	return hex.EncodeToString(b)
}

// readAll returns every known project, newest first. A damaged record hides
// its own project only.
func readAll(dir string) ([]Project, error) {
	entries, err := os.ReadDir(dir)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("the list of projects cannot be read: %w", err)
	}
	var all []Project
	for _, e := range entries {
		if !e.IsDir() {
			continue
		}
		data, err := os.ReadFile(filepath.Join(dir, e.Name(), recordName))
		if errors.Is(err, fs.ErrNotExist) {
			continue
		}
		if err != nil {
			return nil, fmt.Errorf("the list of projects cannot be read: %w", err)
		}
		var p Project
		if json.Unmarshal(data, &p) == nil && p.ID == e.Name() {
			all = append(all, p)
		}
	}
	slices.SortFunc(all, func(a, b Project) int {
		return cmp.Or(b.Opened.Compare(a.Opened), cmp.Compare(a.ID, b.ID))
	})
	return all, nil
}

// save replaces the record of a project in one step.
func save(dir string, p Project) error {
	data, err := json.Marshal(p)
	if err != nil {
		return err
	}
	home := filepath.Join(dir, p.ID)
	if err := os.MkdirAll(home, 0o700); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(home, ".new-*") // mode 0600
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name()) // finds nothing after the rename
	_, err = tmp.Write(data)
	if err = errors.Join(err, tmp.Sync(), tmp.Close()); err != nil {
		return err
	}
	return os.Rename(tmp.Name(), filepath.Join(home, recordName))
}

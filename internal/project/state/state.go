package state

import (
	"bytes"
	"cmp"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"
	"unicode/utf8"
)

// Record is one saved thing. Bytes are never looked into.
type Record struct {
	Kind  string
	Key   string
	Bytes []byte
	Time  time.Time
}

// header is the first line of a record's file; the bytes follow as they are.
type header struct {
	Kind string    `json:"kind"`
	Key  string    `json:"key"`
	Time time.Time `json:"time"`
	Hash string    `json:"sha256,omitempty"`
}

const (
	suffix     = ".record"
	unfinished = ".new-" // begins the name of a file until its put ends
)

// Store keeps the records of one project below one folder: a folder per kind, a
// file per record. Every put is a rename onto the record's own file, so there
// is nothing two programs have to take turns for and the store needs no lock.
type Store struct{ Dir string }

// Put saves a record in one step, in place of the one with the same kind and key.
func (s Store) Put(r Record) error {
	if r.Kind == "" || r.Key == "" || !utf8.ValidString(r.Kind) || !utf8.ValidString(r.Key) {
		return errors.New("A record needs a valid kind and key.")
	}
	if _, _, err := s.Get(r.Kind, r.Key); err != nil {
		return err
	}
	if err := s.put(r); err != nil {
		return errors.New("Marshal could not save the record.")
	}
	return nil
}

func (s Store) put(r Record) error {
	head, err := json.Marshal(header{r.Kind, r.Key, r.Time, digest(r.Bytes)})
	if err != nil {
		return err
	}
	dir := s.kindDir(r.Kind)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(dir, unfinished+"*") // mode 0600
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name()) // finds nothing after the rename
	_, err = tmp.Write(slices.Concat(head, []byte("\n"), r.Bytes))
	if err = errors.Join(err, tmp.Sync(), tmp.Close()); err != nil {
		return err
	}
	if err := os.Rename(tmp.Name(), s.file(r.Kind, r.Key)); err != nil {
		return err
	}
	// Ask the disk to keep the new name too. Some file systems refuse this for a
	// folder; the record is whole either way.
	if d, err := os.Open(dir); err == nil {
		_ = d.Sync()
		d.Close()
	}
	return nil
}

// Get returns a record, and false when there is none.
func (s Store) Get(kind, key string) (Record, bool, error) {
	r, err := read(s.file(kind, key))
	if errors.Is(err, fs.ErrNotExist) {
		return Record{}, false, nil
	}
	if err != nil {
		return Record{}, false, unreadable
	}
	return r, true, nil
}

// List returns the records of a kind, oldest first. When some cannot be read,
// the others are returned together with the error.
func (s Store) List(kind string) ([]Record, error) {
	dir := s.kindDir(kind)
	entries, err := os.ReadDir(dir)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, unreadable
	}
	var all []Record
	var failed error
	for _, e := range entries {
		if !strings.HasSuffix(e.Name(), suffix) {
			continue // a put that did not end
		}
		r, err := read(filepath.Join(dir, e.Name()))
		if errors.Is(err, fs.ErrNotExist) {
			continue // deleted since the folder was read
		}
		if err != nil {
			failed = unreadable
			continue
		}
		all = append(all, r)
	}
	slices.SortFunc(all, func(a, b Record) int {
		return cmp.Or(a.Time.Compare(b.Time), cmp.Compare(a.Key, b.Key))
	})
	return all, failed
}

// Delete removes a record, and what a save of it left that did not end: those files
// hold its words too. Removing one that is not there is no error.
func (s Store) Delete(kind, key string) error {
	err := s.dropUnfinished(kind, key) // first, so that a Delete that fails here can be done again
	if err == nil {
		err = remove(s.file(kind, key))
	}
	if err != nil {
		return errors.New("Marshal could not delete the record.")
	}
	return nil
}

// dropUnfinished removes the files of puts of this record that never got its name. Those of
// other records stay, because another program can be saving one of them just now. So does one
// without a whole first line, until it is old: a put that runs looks like that, and one that
// was killed there had not come to the words yet. DropAllUnfinished takes the rest.
func (s Store) dropUnfinished(kind, key string) error {
	files, err := unfinishedIn(s.kindDir(kind))
	if err != nil {
		return err
	}
	for _, file := range files {
		data, err := os.ReadFile(file)
		if errors.Is(err, fs.ErrNotExist) {
			continue // it was saved since the folder was read
		}
		if err != nil && !errors.Is(err, fs.ErrPermission) { // no put makes one that is closed to its own user
			return err
		}
		first, _, whole := bytes.Cut(data, []byte("\n"))
		var h header
		if err == nil && !whole {
			if info, err := os.Stat(file); err != nil || time.Since(info.ModTime()) < time.Hour {
				continue
			}
		} else if json.Unmarshal(first, &h) == nil && h.Key != "" && h.Key != key {
			continue
		}
		if err := remove(file); err != nil {
			return err
		}
	}
	return nil
}

// DropAllUnfinished removes the files of all puts that did not end, whatever record they
// were of. Nobody may put anything meanwhile. What cannot be removed stays for the next time.
func (s Store) DropAllUnfinished() {
	for _, file := range s.allUnfinished() {
		_ = remove(file)
	}
}

// HasUnfinished reports whether there is a file of a put that did not end, or that runs.
func (s Store) HasUnfinished() bool { return len(s.allUnfinished()) > 0 }

func (s Store) allUnfinished() (files []string) {
	kinds, _ := os.ReadDir(s.Dir)
	for _, kind := range kinds {
		if kind.IsDir() {
			found, _ := unfinishedIn(filepath.Join(s.Dir, kind.Name()))
			files = append(files, found...)
		}
	}
	return files
}

func unfinishedIn(dir string) (files []string, err error) {
	entries, err := os.ReadDir(dir)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	for _, e := range entries {
		if strings.HasPrefix(e.Name(), unfinished) && e.Type().IsRegular() {
			files = append(files, filepath.Join(dir, e.Name()))
		}
	}
	return files, err
}

func remove(file string) error {
	if err := os.Remove(file); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	return nil
}

var unreadable = errors.New("Marshal could not read a saved record.")

func digest(data []byte) string {
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:])
}

// ValidRecord checks a staged record before a restore can replace live data.
func ValidRecord(path string) bool {
	_, err := read(path)
	return err == nil
}

func read(path string) (Record, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return Record{}, err
	}
	return parse(filepath.Base(filepath.Dir(path)), filepath.Base(path), data)
}

// parse reads what a file of a record has in it. Its folder and its own name have to fit.
func parse(dir, base string, data []byte) (Record, error) {
	first, rest, whole := bytes.Cut(data, []byte("\n"))
	var h header
	if !whole || json.Unmarshal(first, &h) != nil || h.Kind == "" || h.Key == "" || h.Time.IsZero() ||
		base != name(h.Key)+suffix || dir != name(h.Kind) ||
		h.Hash != "" && h.Hash != digest(rest) {
		return Record{}, unreadable
	}
	return Record{Kind: h.Kind, Key: h.Key, Bytes: rest, Time: h.Time}, nil
}

// Kinds and keys are free text, so files are named by their hash: no length, no
// slash and no capital letter can make two of them meet.
func (s Store) kindDir(kind string) string { return filepath.Join(s.Dir, name(kind)) }

func (s Store) file(kind, key string) string {
	return filepath.Join(s.kindDir(kind), name(key)+suffix)
}

func name(text string) string {
	return digest([]byte(text))
}

// HasWork excludes browser keys left by a folder switch.
func (s Store) HasWork() bool {
	dirs, _ := os.ReadDir(s.Dir)
	for _, dir := range dirs {
		if !dir.IsDir() || dir.Name() == name("web") {
			continue
		}
		files, _ := os.ReadDir(filepath.Join(s.Dir, dir.Name()))
		for _, file := range files {
			if file.Type().IsRegular() && filepath.Ext(file.Name()) == suffix {
				return true
			}
		}
	}
	return false
}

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

const suffix = ".record"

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
	tmp, err := os.CreateTemp(dir, ".new-*") // mode 0600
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

// Delete removes a record. Removing one that is not there is no error.
func (s Store) Delete(kind, key string) error {
	err := os.Remove(s.file(kind, key))
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return errors.New("Marshal could not delete the record.")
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
	first, rest, whole := bytes.Cut(data, []byte("\n"))
	var h header
	if !whole || json.Unmarshal(first, &h) != nil || h.Kind == "" || h.Key == "" || h.Time.IsZero() ||
		filepath.Base(path) != name(h.Key)+suffix || filepath.Base(filepath.Dir(path)) != name(h.Kind) ||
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

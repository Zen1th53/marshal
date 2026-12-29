package state

import (
	"bytes"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
)

// Stay takes the records of a kind along into another store that is about to take the
// place of this one. One that is in both stays as the later of them. With removes, a
// record of that kind is taken out there when it is gone here and one of the kind has
// its key; while it is still here, that one is not taken along. Records are told apart
// by their files, so one that cannot be read counts too. It stays unreadable, unless it
// removes something and the other store has it whole.
func (s Store) Stay(into Store, kind, removes string) error {
	entries, err := os.ReadDir(s.kindDir(kind))
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	for _, e := range entries {
		if !strings.HasSuffix(e.Name(), suffix) {
			continue // a put that did not end
		}
		if removes != "" {
			there, err := s.has(removes, e.Name())
			if err != nil {
				return err
			}
			if there {
				continue
			}
			if err := os.Remove(filepath.Join(into.kindDir(removes), e.Name())); err != nil && !errors.Is(err, fs.ErrNotExist) {
				return err
			}
		}
		from, to := filepath.Join(s.kindDir(kind), e.Name()), filepath.Join(into.kindDir(kind), e.Name())
		mine, damaged := read(from)
		other, err := read(to)
		if err == nil && (damaged == nil && other.Time.After(mine.Time) || damaged != nil && removes != "") {
			continue
		}
		if err := carry(from, to); err != nil {
			return err
		}
	}
	return nil
}

func carry(from, to string) error {
	data, err := os.ReadFile(from)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(to), 0o700); err != nil {
		return err
	}
	f, err := os.OpenFile(to, os.O_CREATE|os.O_TRUNC|os.O_WRONLY, 0o600)
	if err != nil {
		return err
	}
	_, err = f.Write(data)
	return errors.Join(err, f.Sync(), f.Close())
}

// Gone returns a function that tells of a record in another place, by its file as
// "<kind>/<name>", whether it is of the kind removes and gone here: a record of kind has
// its key, and it is not here any more. Stay judges the same way. within may be nil. It is
// asked for the bytes of one that is not here and that no record of kind has the key of: it
// names the key of the record that took over what this one said, or "". It goes with that one.
// stuck means that it cannot be told, because something here cannot be read. The function is
// nil when nothing is gone.
func (s Store) Gone(kind, removes string, within func([]byte) string) (func(file string, read func() ([]byte, error)) (goes, stuck bool), error) {
	entries, err := os.ReadDir(s.kindDir(kind))
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return nil, unreadable
	}
	gone := map[string]bool{}
	for _, e := range entries {
		if !strings.HasSuffix(e.Name(), suffix) {
			continue // a put that did not end
		}
		there, err := s.has(removes, e.Name())
		if err != nil {
			return nil, unreadable
		}
		if !there {
			gone[e.Name()] = true
		}
	}
	if len(gone) == 0 {
		return nil, nil
	}
	return func(file string, read func() ([]byte, error)) (goes, stuck bool) {
		dir, base, _ := strings.Cut(file, "/")
		if dir != name(removes) {
			return false, false
		}
		if gone[base] {
			return true, false
		}
		if within == nil {
			return false, false
		}
		if there, err := s.has(removes, base); there || err != nil {
			return false, err != nil
		}
		data, err := read()
		if err != nil {
			return false, false // whoever gave read knows it
		}
		_, saved, _ := bytes.Cut(data, []byte("\n"))
		key := within(saved)
		return key != "" && gone[name(key)+suffix], false
	}, nil
}

// Trace is a kind whose records say that one of another kind is gone. Tells is asked for the
// bytes of one: whether it says words that it should not say any more. It may be nil.
type Trace struct {
	Kind  string
	Tells func(record []byte) bool
}

// Outdated returns a function that tells of a record in another place, by its file as
// "<kind>/<name>", whether it is a trace that has to go because it tells. That is so when the
// record of the kind removes is gone here, and the traces of it here can be read and do not
// tell: those take its place then. A damaged one goes too, as nobody knows what is in it. When
// a trace here is damaged, or tells as well, or there is none, the other one is stuck: it can
// be the only one that says so.
func (s Store) Outdated(removes string, traces []Trace) (func(file string, read func() ([]byte, error)) (goes, stuck bool), error) {
	quiet := map[string]bool{} // for what is gone: whether all that says so here is as it should be
	tells := map[string]func([]byte) bool{}
	for _, t := range traces {
		if t.Tells != nil {
			tells[name(t.Kind)] = t.Tells
		}
		entries, err := os.ReadDir(s.kindDir(t.Kind))
		if err != nil && !errors.Is(err, fs.ErrNotExist) {
			return nil, unreadable
		}
		for _, e := range entries {
			if !strings.HasSuffix(e.Name(), suffix) {
				continue // a put that did not end
			}
			there, err := s.has(removes, e.Name())
			if err != nil {
				return nil, unreadable
			}
			if there {
				continue
			}
			r, err := read(filepath.Join(s.kindDir(t.Kind), e.Name()))
			if errors.Is(err, fs.ErrNotExist) {
				continue // deleted since the folder was read
			}
			before, known := quiet[e.Name()]
			quiet[e.Name()] = (before || !known) && err == nil && (t.Tells == nil || !t.Tells(r.Bytes))
		}
	}
	return func(file string, read func() ([]byte, error)) (goes, stuck bool) {
		dir, base, _ := strings.Cut(file, "/")
		asked := tells[dir]
		if asked == nil {
			return false, false
		}
		if there, err := s.has(removes, base); there || err != nil {
			return false, err != nil
		}
		data, err := read()
		if err != nil {
			return false, false // whoever gave read knows it
		}
		if r, err := parse(dir, base, data); err == nil && !asked(r.Bytes) {
			return false, false
		}
		return quiet[base], !quiet[base]
	}, nil
}

func (s Store) has(kind, file string) (bool, error) {
	_, err := os.Lstat(filepath.Join(s.kindDir(kind), file))
	if errors.Is(err, fs.ErrNotExist) {
		return false, nil
	}
	return err == nil, err
}

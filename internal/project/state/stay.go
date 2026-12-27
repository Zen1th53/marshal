package state

import (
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
			_, err := os.Lstat(filepath.Join(s.kindDir(removes), e.Name()))
			if err == nil {
				continue
			}
			if !errors.Is(err, fs.ErrNotExist) {
				return err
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

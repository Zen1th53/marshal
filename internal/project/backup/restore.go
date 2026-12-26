package backup

import (
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"slices"
)

// Restore puts a copy in the place of what home has now. The whole copy is
// checked before anything is touched. What is there now is first saved as a copy
// of its own, which is returned, so that the way back is the same click. When
// something fails, home is as it was. A named place that was not there when the
// copy was made is not there afterwards either.
//
// The journal is brought back only when there is none: what happened since then
// did happen. now says which project home belongs to.
func (s *Shelf) Restore(id, home string, now Manifest) (before Copy, err error) {
	file, err := s.find(id)
	if err != nil {
		return Copy{}, err
	}
	m, err := check(file, nil)
	if err != nil {
		return Copy{}, err
	}
	if err := os.MkdirAll(home, 0o700); err != nil {
		return Copy{}, err
	}
	// Beside what it replaces, so that putting it there is a rename.
	work, err := os.MkdirTemp(home, ".restore-*")
	if err != nil {
		return Copy{}, fmt.Errorf("the copy cannot be unpacked: %w", err)
	}
	defer os.RemoveAll(work)
	fresh, old := filepath.Join(work, "new"), filepath.Join(work, "old")
	if _, err := check(file, func(name string, in io.Reader) error {
		return unpack(filepath.Join(fresh, filepath.FromSlash(name)), in)
	}); err != nil {
		return Copy{}, fmt.Errorf("the copy cannot be unpacked: %w", err)
	}
	named := slices.Concat(m.Places, m.Absent)
	now.Places, now.Safety = named, true
	if before, err = s.Save(home, now); err != nil {
		return Copy{}, err
	}

	parts := []string{records}
	for _, p := range named {
		parts = append(parts, path.Join(places, p))
	}
	if _, err := os.Lstat(filepath.Join(home, journal)); errors.Is(err, fs.ErrNotExist) {
		parts = append(parts, journal)
	}
	var back []func() error
	for _, part := range parts {
		part = filepath.FromSlash(part)
		undo, err := replace(filepath.Join(home, part), filepath.Join(fresh, part), filepath.Join(old, part))
		back = append(back, undo...)
		if err != nil {
			for i := len(back) - 1; i >= 0; i-- {
				err = errors.Join(err, back[i]())
			}
			return before, fmt.Errorf("the copy cannot be brought back: %w", err)
		}
	}
	return before, nil
}

// replace moves what is at place to old and fresh to place. Either may be
// missing. undo are the steps back, for what was done.
func replace(place, fresh, old string) (undo []func() error, err error) {
	move := func(from, to string) error {
		if err := os.MkdirAll(filepath.Dir(to), 0o700); err != nil {
			return err
		}
		err := os.Rename(from, to)
		if errors.Is(err, fs.ErrNotExist) {
			return nil
		}
		if err == nil {
			undo = append(undo, func() error { return os.Rename(to, from) })
		}
		return err
	}
	if err = move(place, old); err == nil {
		err = move(fresh, place)
	}
	return undo, err
}

func unpack(to string, in io.Reader) error {
	if err := os.MkdirAll(filepath.Dir(to), 0o700); err != nil {
		return err
	}
	f, err := os.OpenFile(to, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
	if err != nil {
		return err
	}
	_, err = io.Copy(f, in)
	return errors.Join(err, f.Sync(), f.Close())
}

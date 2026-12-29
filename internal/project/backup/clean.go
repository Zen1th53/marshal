package backup

import (
	"archive/zip"
	"context"
	"encoding/json"
	"errors"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"
)

// Taken says that records were taken out of a copy after it was made: when, and how
// many. It does not say which.
type Taken struct {
	At    time.Time `json:"at"`
	Count int       `json:"count"`
}

// Goes decides about one record, named as "<kind>/<key>.record". read gives its bytes.
type Goes func(name string, read func() ([]byte, error)) bool

// Left is what could not be cleaned.
type Left struct {
	ID     string    // "" when it is not a copy with a name
	Made   time.Time // zero when that is not known
	Folder string    // of the project; "" when that is not known
	Why    string
	Holds  bool // it has records that should go; otherwise nobody could look
}

const (
	unfinished = ".new-" // begins the name of a file until it is whole

	linked      = "This copy is a link to a file elsewhere, which Marshal does not change."
	notOurs     = "This copy belongs to another project."
	unwritable  = "Marshal could not write this copy anew."
	unreadable  = "This copy cannot be read."
	halfSaved   = "A copy that was not saved to the end could not be removed."
	asideStayed = "What an earlier restore left could not be cleaned."
)

var errMoved = errors.New("Another program changed this copy.")

// Clean takes the records that go out of every copy that is ours. A copy is written anew
// beside itself, checked, and only then takes its own place, so at any moment the one or
// the other is there, whole. All else in it stays the same byte for byte, and it says when
// and how many went. A copy that cannot be cleaned stays as it is and is returned.
//
// It can be cut off anywhere and done again. What it left beside goes with DropUnfinished.
func (s *Shelf) Clean(ctx context.Context, ours func(Manifest) bool, goes Goes) (cleaned int, left []Left, err error) {
	entries, err := os.ReadDir(s.Dir)
	if err != nil {
		if _, none := os.Lstat(s.Dir); errors.Is(none, fs.ErrNotExist) {
			return 0, nil, nil
		}
		return 0, nil, errors.New("Marshal could not list the copies.") // also when the folder is a link to a disk that is away
	}
	for _, e := range entries {
		if err = ctx.Err(); err != nil {
			break
		}
		id, ok := strings.CutSuffix(e.Name(), suffix)
		if !ok || !copyID.MatchString(id) {
			continue
		}
		did, stays := s.clean(id, ours, goes)
		if did {
			cleaned++
		}
		if stays.Why != "" {
			left = append(left, stays)
		}
	}
	if cleaned > 0 {
		// Ask the disk to keep the new files too. Some file systems refuse this for a folder.
		if d, err := os.Open(s.Dir); err == nil {
			_ = d.Sync()
			d.Close()
		}
		s.wake()
	}
	return cleaned, left, err
}

func (s *Shelf) clean(id string, ours func(Manifest) bool, goes Goes) (did bool, left Left) {
	for range 3 {
		did, stays, err := s.cleanOnce(id, ours, goes)
		if !errors.Is(err, errMoved) {
			return did, stays
		}
		left = stays
	}
	return false, left
}

func (s *Shelf) cleanOnce(id string, ours func(Manifest) bool, goes Goes) (did bool, left Left, err error) {
	left = Left{ID: id}
	left.Made, _ = time.Parse(idTime, id[:min(len(id), len(idTime))])
	why := func(text string, holds bool) (bool, Left, error) {
		left.Why, left.Holds = text, holds
		return false, left, nil
	}
	is, err := os.Lstat(s.file(id))
	if errors.Is(err, fs.ErrNotExist) {
		return false, Left{}, nil // removed meanwhile
	}
	f, errOpen := os.Open(s.file(id))
	if err != nil || errOpen != nil {
		return why(unreadable, false)
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil {
		return why(unreadable, false)
	}
	z, err := zip.NewReader(f, info.Size())
	if err != nil {
		return why(ErrDamaged.Error(), false)
	}
	m, errSays := says(z)
	if m.Folder != "" {
		left.Folder = m.Folder
	}
	if !m.Made.IsZero() {
		left.Made = m.Made
	}
	out := map[string]bool{}
	look := func(name string, read func() ([]byte, error)) {
		if recordName.MatchString(name) && goes(strings.TrimPrefix(name, records+"/"), read) {
			out[name] = true
		}
	}
	for _, one := range z.File {
		look(one.Name, func() ([]byte, error) {
			in, err := one.Open()
			if err != nil {
				return nil, err
			}
			defer in.Close()
			return io.ReadAll(in)
		})
	}
	switch {
	case errSays != nil && !errors.Is(errSays, errNewer):
		return why(errSays.Error(), len(out) > 0)
	case len(out) == 0:
		return false, Left{}, nil
	case errSays != nil:
		return why(errSays.Error(), true)
	case !ours(m):
		return why(notOurs, true)
	case !is.Mode().IsRegular():
		return why(linked, true)
	}

	m.Files = slices.DeleteFunc(m.Files, func(f file) bool { return out[f.Name] })
	m.Taken = append(m.Taken, Taken{time.Now().UTC(), len(out)})
	err = s.beside(func(to *os.File) error {
		w := zip.NewWriter(to)
		for _, one := range z.File {
			if one.Name == manifest || out[one.Name] {
				continue
			}
			if err := w.Copy(one); err != nil { // as it is packed
				return err
			}
		}
		return errors.Join(end(w, m), to.Chmod(info.Mode().Perm()))
	}, func(name string, _ Manifest) error {
		// Whoever removed this copy meanwhile does not get it back.
		s.naming.Lock()
		defer s.naming.Unlock()
		if now, err := os.Lstat(s.file(id)); err != nil || !os.SameFile(now, info) {
			return errMoved
		}
		return os.Rename(name, s.file(id))
	})
	switch {
	case err == nil:
		return true, Left{}, nil
	case errors.Is(err, ErrDamaged):
		return why(ErrDamaged.Error(), true)
	}
	left.Why, left.Holds = unwritable, true
	return false, left, err
}

// HasUnfinished reports whether there is a file of a copy that was not saved to the end,
// or that is being saved.
func (s *Shelf) HasUnfinished() bool { return len(s.allUnfinished()) > 0 }

func (s *Shelf) allUnfinished() (files []string) {
	entries, _ := os.ReadDir(s.Dir)
	for _, e := range entries {
		if strings.HasPrefix(e.Name(), unfinished) && e.Type().IsRegular() {
			files = append(files, filepath.Join(s.Dir, e.Name()))
		}
	}
	return files
}

// DropUnfinished removes what saves and cleanings that were cut off left, whatever project
// they were of. Nobody may write a copy meanwhile. It returns those that it could not remove.
func (s *Shelf) DropUnfinished() (left []Left) {
	for _, file := range s.allUnfinished() {
		if err := os.Remove(file); err != nil && !errors.Is(err, fs.ErrNotExist) {
			one := Left{Why: halfSaved}
			if info, err := os.Lstat(file); err == nil {
				one.Made = info.ModTime()
			}
			left = append(left, one)
		}
	}
	return left
}

// CleanAside takes the records that go out of the folders in which FinishUnplanned kept
// what was there before, and all that saves left there which did not end: none runs there.
func CleanAside(home string, goes Goes) (cleaned int, left []Left, err error) {
	folders, err := beginning(home, aside)
	if err != nil {
		return 0, nil, err
	}
	for _, name := range folders {
		removed, holds, failed := 0, false, false
		for _, part := range []string{"old", "new"} {
			root := filepath.Join(home, name, part, records)
			bad := filepath.WalkDir(root, func(at string, e fs.DirEntry, err error) error {
				if err != nil {
					if !errors.Is(err, fs.ErrNotExist) {
						failed = true
					}
					return nil // the others go all the same
				}
				rel, bad := filepath.Rel(root, at)
				if bad != nil || !e.Type().IsRegular() {
					return bad
				}
				if !strings.HasPrefix(e.Name(), unfinished) && !goes(filepath.ToSlash(rel), func() ([]byte, error) { return os.ReadFile(at) }) {
					return nil
				}
				if err := os.Remove(at); err != nil && !errors.Is(err, fs.ErrNotExist) {
					failed, holds = true, true
				} else {
					removed++
				}
				return nil
			})
			failed = failed || bad != nil
		}
		if removed > 0 {
			cleaned++
		}
		if failed {
			one := Left{Why: asideStayed, Holds: holds}
			if info, err := os.Lstat(filepath.Join(home, name)); err == nil {
				one.Made = info.ModTime()
			}
			left = append(left, one)
		}
	}
	return cleaned, left, nil
}

// CleanRecords takes the records that go out of a folder in which a copy was unpacked.
func CleanRecords(root string, goes Goes) error {
	return filepath.WalkDir(root, func(at string, e fs.DirEntry, err error) error {
		if errors.Is(err, fs.ErrNotExist) {
			return nil
		}
		if err != nil || !e.Type().IsRegular() {
			return err
		}
		rel, err := filepath.Rel(root, at)
		if err == nil && goes(filepath.ToSlash(rel), func() ([]byte, error) { return os.ReadFile(at) }) {
			err = os.Remove(at)
		}
		return err
	})
}

// end writes what a copy says about itself, and closes it.
func end(z *zip.Writer, m Manifest) error {
	w, err := z.Create(manifest)
	if err == nil {
		err = json.NewEncoder(w).Encode(m)
	}
	return errors.Join(err, z.Close())
}

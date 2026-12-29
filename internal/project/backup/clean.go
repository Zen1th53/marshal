package backup

import (
	"archive/zip"
	"context"
	"crypto/sha256"
	"encoding/hex"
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

// Goes decides about one record, named as "<kind>/<key>.record". read gives its bytes. stuck
// says that it should go and has to stay, or that this cannot be told, because of what the
// project itself has.
type Goes func(name string, read func() ([]byte, error)) (goes, stuck bool)

// Out is what has to go. Each may be nil.
type Out struct {
	Record Goes
	Lines  func(journal []byte) []byte // the journal without it, or nil when it has nothing
	// File does this to a file. It says whether it did anything, and with an error whether
	// there still is something.
	File func(journal string) (did, holds bool, err error)
}

// Left is what could not be cleaned.
type Left struct {
	ID     string    // "" when it is not a copy with a name
	Made   time.Time // zero when that is not known
	Folder string    // of the project; "" when that is not known
	Why    string
	Holds  bool // it has something that should go; otherwise nobody could look
}

const (
	unfinished = ".new-" // begins the name of a file until it is whole

	linked      = "This copy is a link to a file elsewhere, which Marshal does not change."
	notOurs     = "This copy belongs to another project."
	unwritable  = "Marshal could not write this copy anew."
	unreadable  = "This copy cannot be read."
	halfSaved   = "A copy that was not saved to the end could not be removed."
	stuckHere   = "The project has no good record of its own that could take their place."
	asideStayed = "What an earlier restore left could not be cleaned."
)

var errMoved = errors.New("Another program changed this copy.")

// Clean takes what has to go out of every copy that is ours. A copy is written anew
// beside itself, checked, and only then takes its own place, so at any moment the one or
// the other is there, whole. All else in it stays the same byte for byte, and it says when,
// and how many records went. A copy that cannot be cleaned stays as it is and is returned.
// One of which only a part can go is cleaned and returned.
//
// It can be cut off anywhere and done again. What it left beside goes with DropUnfinished.
func (s *Shelf) Clean(ctx context.Context, ours func(Manifest) bool, out Out) (cleaned int, left []Left, err error) {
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
		did, stays := s.clean(id, ours, out)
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

func (s *Shelf) clean(id string, ours func(Manifest) bool, out Out) (did bool, left Left) {
	for range 3 {
		did, stays, err := s.cleanOnce(id, ours, out)
		if !errors.Is(err, errMoved) {
			return did, stays
		}
		left = stays
	}
	return false, left
}

func (s *Shelf) cleanOnce(id string, ours func(Manifest) bool, out Out) (did bool, left Left, err error) {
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
	mine := ours(m) // what only another project knows of is its own
	gone := map[string]bool{}
	var lines []byte // of the journal, when it changes
	stuck, broken := false, false
	for _, one := range z.File {
		read := func() ([]byte, error) {
			data, err := bytesOf(one)
			broken = broken || err != nil
			return data, err
		}
		switch {
		case recordName.MatchString(one.Name) && out.Record != nil:
			goes, stays := out.Record(strings.TrimPrefix(one.Name, records+"/"), read)
			if goes {
				gone[one.Name] = true
			}
			stuck = stuck || stays && mine
		case one.Name == journal && out.Lines != nil && mine:
			if data, err := read(); err == nil {
				if lines = out.Lines(data); lines != nil && errSays == nil && !m.has(journal, data) {
					broken = true // it would look whole if it was written anew
				}
			}
		}
	}
	goes := len(gone) > 0 || lines != nil
	switch {
	case errSays != nil && !errors.Is(errSays, errNewer):
		return why(errSays.Error(), goes || stuck)
	case !goes && !stuck && !broken:
		return false, Left{}, nil
	case errSays != nil:
		return why(errSays.Error(), goes || stuck)
	case broken:
		return why(ErrDamaged.Error(), goes || stuck)
	case !mine:
		return why(notOurs, true)
	case !is.Mode().IsRegular():
		return why(linked, true)
	case !goes:
		return why(stuckHere, true)
	}

	m.Files = slices.DeleteFunc(m.Files, func(f file) bool { return gone[f.Name] })
	for i := range m.Files {
		if lines != nil && m.Files[i].Name == journal {
			m.Files[i] = about(journal, lines)
		}
	}
	m.Taken = append(m.Taken, Taken{time.Now().UTC(), len(gone)})
	err = s.beside(func(to *os.File) error {
		w := zip.NewWriter(to)
		for _, one := range z.File {
			if one.Name == manifest || gone[one.Name] {
				continue
			}
			if one.Name != journal || lines == nil {
				err = w.Copy(one) // as it is packed
			} else if to, bad := w.Create(journal); bad != nil {
				err = bad
			} else {
				_, err = to.Write(lines)
			}
			if err != nil {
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
	case err == nil && stuck:
		left.Why, left.Holds = stuckHere, true
		return true, left, nil
	case err == nil:
		return true, Left{}, nil
	case errors.Is(err, ErrDamaged):
		return why(ErrDamaged.Error(), true)
	}
	left.Why, left.Holds = unwritable, true
	return false, left, err
}

func bytesOf(one *zip.File) ([]byte, error) {
	in, err := one.Open()
	if err != nil {
		return nil, err
	}
	defer in.Close()
	return io.ReadAll(in) // fails when its checksum does not fit
}

// about is what a copy says about a file with these bytes.
func about(name string, data []byte) file {
	sum := sha256.Sum256(data)
	return file{name, int64(len(data)), hex.EncodeToString(sum[:])}
}

// has reports whether the copy says that this file has these bytes.
func (m Manifest) has(name string, data []byte) bool {
	return slices.Contains(m.Files, about(name, data))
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

// CleanAside takes what has to go out of the folders in which FinishUnplanned kept
// what was there before, and what the copy had, and all that saves left there which did not
// end: none runs there.
func CleanAside(home string, out Out) (cleaned int, left []Left, err error) {
	folders, err := beginning(home, aside)
	if err != nil {
		return 0, nil, err
	}
	for _, name := range folders {
		removed, holds, failed, stuck := 0, false, false, false
		for _, part := range []string{"old", "new"} {
			if out.File != nil {
				did, still, err := out.File(filepath.Join(home, name, part, journal))
				if did {
					removed++
				}
				failed, holds = failed || err != nil, holds || still
			}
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
				if !strings.HasPrefix(e.Name(), unfinished) {
					goes, stays := out.asks(rel, at, func(error) { failed = true })
					stuck = stuck || stays
					if !goes {
						return nil
					}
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
		if failed || stuck {
			one := Left{Why: asideStayed, Holds: holds || stuck}
			if !failed {
				one.Why = stuckHere
			}
			if info, err := os.Lstat(filepath.Join(home, name)); err == nil {
				one.Made = info.ModTime()
			}
			left = append(left, one)
		}
	}
	return cleaned, left, nil
}

// asks is Record for a file. bad is told when it cannot be read.
func (out Out) asks(rel, at string, bad func(error)) (goes, stuck bool) {
	if out.Record == nil {
		return false, false
	}
	return out.Record(filepath.ToSlash(rel), func() ([]byte, error) {
		data, err := os.ReadFile(at)
		if err != nil {
			bad(err)
		}
		return data, err
	})
}

// CleanUnpacked takes what has to go out of the records and the journal of a copy that was
// unpacked. A record that is stuck stays.
func CleanUnpacked(root string, out Out) error {
	if out.File != nil {
		if _, _, err := out.File(filepath.Join(filepath.Dir(root), journal)); err != nil {
			return err
		}
	}
	return filepath.WalkDir(root, func(at string, e fs.DirEntry, err error) error {
		if errors.Is(err, fs.ErrNotExist) {
			return nil
		}
		if err != nil || !e.Type().IsRegular() {
			return err
		}
		rel, err := filepath.Rel(root, at)
		if err != nil {
			return err
		}
		var bad error
		if goes, _ := out.asks(rel, at, func(err error) { bad = err }); goes {
			return os.Remove(at)
		}
		return bad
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

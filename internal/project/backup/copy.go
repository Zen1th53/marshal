package backup

import (
	"archive/zip"
	"cmp"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"sync"
	"time"
)

// Manifest is what a copy says about itself. It lies in the copy.
type Manifest struct {
	Form    int       `json:"form"`
	Project string    `json:"project"`
	Folder  string    `json:"folder"` // the project's folder when the copy was made
	Made    time.Time `json:"made"`
	Safety  bool      `json:"safety,omitempty"` // Marshal made it by itself before another one was brought back
	Places  []string  `json:"places,omitempty"`
	Absent  []string  `json:"absent,omitempty"` // named, but not there when the copy was made
	Files   []file    `json:"files"`
}

type file struct {
	Name string `json:"name"`
	Size int64  `json:"size"`
	Hash string `json:"sha256"`
}

// Copy is a saved copy. ID is its name in the folder of the copies.
type Copy struct {
	ID   string
	Size int64 // of the copy, in bytes
	Manifest
}

const (
	form     = 2 // with single files among the places; without them a copy says 1
	suffix   = ".marshal-copy"
	manifest = "manifest.json"
	journal  = "journal.jsonl"
	records  = "records"
	places   = "places"
)

var (
	// ErrDamaged refuses a copy that is not whole any more.
	ErrDamaged = errors.New("this copy is damaged")
	// ErrGone means that there is no such copy.
	ErrGone = errors.New("this copy is not there any more")

	copyID     = regexp.MustCompile(`^[0-9a-z-]+$`)
	recordName = regexp.MustCompile(`^records/[0-9a-f]{64}/[0-9a-f]{64}\.record$`)
	placeName  = regexp.MustCompile(`^[a-z0-9-]+(/[a-z0-9-]+)*(/[a-z0-9-]+(\.[a-z0-9-]+)+)?$`)
)

// single reports whether a place is one file. The dot says so.
func single(place string) bool { return strings.Contains(place, ".") }

// Shelf is the folder with the copies of all projects of this user.
type Shelf struct {
	Dir string

	mu    sync.Mutex
	wakes map[chan struct{}]bool // one for each Changed that runs
}

// Save copies the records, the journal and the named places from home, the
// project's state place. A place is named as "architecture" or, for a folder in
// it, "architecture/map". A last name with a dot is one file:
// "architecture/map.json". Of one that is not there the copy says so.
func (s *Shelf) Save(home string, m Manifest) (Copy, error) {
	c, err := s.save(home, m)
	if err != nil {
		return Copy{}, fmt.Errorf("the copy cannot be saved: %w", err)
	}
	return c, nil
}

func (s *Shelf) save(home string, m Manifest) (Copy, error) {
	m.Form, m.Made, m.Files, m.Absent = 1, time.Now().UTC(), nil, nil
	var there []string
	for _, p := range m.Places {
		p = strings.ToLower(p)
		if !placeName.MatchString(p) {
			return Copy{}, fmt.Errorf("%q cannot name a folder or a file in one", p)
		}
		info, err := os.Lstat(filepath.Join(home, places, filepath.FromSlash(p)))
		switch {
		case errors.Is(err, fs.ErrNotExist):
			if !slices.Contains(m.Absent, p) {
				m.Absent = append(m.Absent, p)
			}
		case err != nil:
			return Copy{}, err
		case slices.Contains(there, p):
		case single(p) && info.Mode().IsRegular(), !single(p) && info.IsDir():
			there = append(there, p)
		}
	}
	m.Places = slices.DeleteFunc(slices.Clone(there), func(p string) bool { // one that lies in another
		return slices.ContainsFunc(there, func(o string) bool { return strings.HasPrefix(p, o+"/") })
	})
	if slices.ContainsFunc(m.Places, single) {
		m.Form = form
	}
	return s.keep(m.Made, func(f *os.File) error {
		z := zip.NewWriter(f)
		roots := []string{journal, records}
		for _, p := range m.Places {
			roots = append(roots, path.Join(places, p))
		}
		for _, root := range roots {
			err := filepath.WalkDir(filepath.Join(home, filepath.FromSlash(root)), func(at string, e fs.DirEntry, err error) error {
				if errors.Is(err, fs.ErrNotExist) {
					return nil // not there, or gone meanwhile
				}
				if err != nil || !e.Type().IsRegular() || strings.HasPrefix(e.Name(), ".new-") { // a save that did not end
					return err
				}
				rel, err := filepath.Rel(home, at)
				if err != nil {
					return err
				}
				name := filepath.ToSlash(rel)
				if !m.allows(name) {
					return nil // nothing of Marshal
				}
				one, err := put(z, name, at)
				if errors.Is(err, fs.ErrNotExist) {
					return nil
				}
				m.Files = append(m.Files, one)
				return err
			})
			if err != nil {
				return err
			}
		}
		w, err := z.Create(manifest)
		if err == nil {
			err = json.NewEncoder(w).Encode(m)
		}
		return errors.Join(err, z.Close())
	})
}

func put(z *zip.Writer, name, from string) (file, error) {
	in, err := os.Open(from)
	if err != nil {
		return file{}, err
	}
	defer in.Close()
	w, err := z.Create(name)
	if err != nil {
		return file{}, err
	}
	sum := sha256.New()
	n, err := io.Copy(io.MultiWriter(w, sum), in)
	return file{name, n, hex.EncodeToString(sum.Sum(nil))}, err
}

// keep writes a copy beside the others, checks it, and only then names it.
func (s *Shelf) keep(made time.Time, write func(*os.File) error) (Copy, error) {
	if err := os.MkdirAll(s.Dir, 0o700); err != nil {
		return Copy{}, err
	}
	f, err := os.CreateTemp(s.Dir, ".new-*") // mode 0600
	if err != nil {
		return Copy{}, err
	}
	defer os.Remove(f.Name()) // finds nothing after the rename
	err = write(f)
	if err = errors.Join(err, f.Sync(), f.Close()); err != nil {
		return Copy{}, err
	}
	m, err := check(f.Name(), nil)
	if err != nil {
		return Copy{}, err
	}
	if made.IsZero() {
		made = m.Made
	}
	random := make([]byte, 4)
	rand.Read(random) // never fails
	id := made.UTC().Format("20060102-150405") + "-" + hex.EncodeToString(random)
	if err := os.Rename(f.Name(), s.file(id)); err != nil {
		return Copy{}, err
	}
	s.wake()
	return s.read(id)
}

// Take adds a copy that was carried here from elsewhere, when it is whole.
func (s *Shelf) Take(from io.Reader) (Copy, error) {
	c, err := s.keep(time.Time{}, func(f *os.File) error {
		_, err := io.Copy(f, from)
		return err
	})
	if err != nil {
		return Copy{}, fmt.Errorf("the copy cannot be taken in: %w", err)
	}
	return c, nil
}

// List returns the copies, the newest first. Those that cannot be read are left
// out, and counted.
func (s *Shelf) List() (all []Copy, unreadable int, err error) {
	entries, err := os.ReadDir(s.Dir)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, 0, nil
	}
	if err != nil {
		return nil, 0, fmt.Errorf("the copies cannot be listed: %w", err)
	}
	for _, e := range entries {
		id, ok := strings.CutSuffix(e.Name(), suffix)
		if !ok {
			continue
		}
		c, err := s.read(id)
		if errors.Is(err, ErrGone) {
			continue
		}
		if err != nil {
			unreadable++
			continue
		}
		all = append(all, c)
	}
	slices.SortFunc(all, func(a, b Copy) int { return cmp.Or(b.Made.Compare(a.Made), cmp.Compare(a.ID, b.ID)) })
	return all, unreadable, nil
}

// read reads what a copy says about itself, without checking its files.
func (s *Shelf) read(id string) (Copy, error) {
	file, err := s.find(id)
	if err != nil {
		return Copy{}, err
	}
	z, err := zip.OpenReader(file)
	if err != nil {
		return Copy{}, ErrDamaged
	}
	defer z.Close()
	m, err := says(&z.Reader)
	if err != nil {
		return Copy{}, err
	}
	info, err := os.Stat(file)
	if err != nil {
		return Copy{}, err
	}
	return Copy{ID: id, Size: info.Size(), Manifest: m}, nil
}

// Check reads a copy through and refuses one that is not whole.
func (s *Shelf) Check(id string) error {
	file, err := s.find(id)
	if err == nil {
		_, err = check(file, nil)
	}
	return err
}

// Open gives a copy as one file, to be carried elsewhere.
func (s *Shelf) Open(id string) (io.ReadCloser, error) {
	file, err := s.find(id)
	if err != nil {
		return nil, err
	}
	return os.Open(file)
}

// Remove removes a copy. Removing one that is not there is no error.
func (s *Shelf) Remove(id string) error {
	file, err := s.find(id)
	if errors.Is(err, ErrGone) {
		return nil
	}
	if err == nil {
		err = os.Remove(file)
		s.wake()
	}
	return err
}

func (s *Shelf) file(id string) string { return filepath.Join(s.Dir, id+suffix) }

func (s *Shelf) find(id string) (string, error) {
	if !copyID.MatchString(id) {
		return "", ErrGone
	}
	if _, err := os.Stat(s.file(id)); errors.Is(err, fs.ErrNotExist) {
		return "", ErrGone
	} else if err != nil {
		return "", err
	}
	return s.file(id), nil
}

const longestManifest = 256 << 20

func says(z *zip.Reader) (m Manifest, err error) {
	for _, f := range z.File {
		if f.Name != manifest {
			continue
		}
		in, err := f.Open()
		if err != nil {
			return m, ErrDamaged
		}
		data, err := io.ReadAll(io.LimitReader(in, longestManifest)) // fails when its checksum does not fit
		in.Close()
		if err != nil || json.Unmarshal(data, &m) != nil {
			return m, ErrDamaged
		}
		if m.Form > form {
			return m, errors.New("this copy was made by a newer Marshal")
		}
		for _, p := range slices.Concat(m.Places, m.Absent) {
			if !placeName.MatchString(p) {
				return m, ErrDamaged
			}
		}
		return m, nil
	}
	return m, ErrDamaged
}

// allows reports whether a file of this name belongs into a copy.
func (m Manifest) allows(name string) bool {
	if name == journal || recordName.MatchString(name) {
		return true
	}
	return fs.ValidPath(name) && filepath.IsLocal(filepath.FromSlash(name)) && !strings.Contains(name, `\`) &&
		slices.ContainsFunc(m.Places, func(p string) bool {
			if p = places + "/" + p; single(p) {
				return name == p
			}
			return strings.HasPrefix(name, p+"/")
		})
}

// check reads the whole copy, and hands each file to use when that is given.
// Nothing may be missing, changed or there without being named.
func check(file string, use func(name string, in io.Reader) error) (Manifest, error) {
	z, err := zip.OpenReader(file)
	if err != nil {
		return Manifest{}, ErrDamaged
	}
	defer z.Close()
	m, err := says(&z.Reader)
	if err != nil {
		return m, err
	}
	there := map[string]*zip.File{}
	for _, f := range z.File {
		if there[f.Name] != nil {
			return m, ErrDamaged
		}
		there[f.Name] = f
	}
	if len(there) != len(m.Files)+1 {
		return m, ErrDamaged
	}
	for _, f := range m.Files {
		packed := there[f.Name]
		if packed == nil || !m.allows(f.Name) {
			return m, ErrDamaged
		}
		in, err := packed.Open()
		if err != nil {
			return m, ErrDamaged
		}
		sum := sha256.New()
		counted := &counter{}
		// One byte more than it says is enough to see that it says too little.
		read := io.TeeReader(io.LimitReader(in, f.Size+1), io.MultiWriter(sum, counted))
		if use != nil {
			if err := use(f.Name, read); err != nil {
				in.Close()
				return m, err
			}
		} else if _, err := io.Copy(io.Discard, read); err != nil {
			in.Close()
			return m, ErrDamaged
		}
		in.Close()
		if counted.n != f.Size || hex.EncodeToString(sum.Sum(nil)) != f.Hash {
			return m, ErrDamaged
		}
	}
	return m, nil
}

type counter struct{ n int64 }

func (c *counter) Write(p []byte) (int, error) {
	c.n += int64(len(p))
	return len(p), nil
}
